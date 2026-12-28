package backup

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Options selects what a backup covers and where it lands.
type Options struct {
	// OutputDir is the parent directory backups are created in. Empty means
	// <repo>/backups.
	OutputDir string

	// Name is the backup directory's name. Empty means netmon-<UTC timestamp>.
	Name string

	// Only, when set, restricts the backup to these components.
	Only []Component

	// Skip omits components. Mutually exclusive with Only.
	Skip []Component

	// KeepStopped leaves the stack down afterwards instead of starting exactly
	// what was running.
	KeepStopped bool

	// MIBTree backs up this directory as the MIB source tree instead of the one
	// the compose file bind-mounts. A restore passes the destination it is about
	// to empty, so the safety copy is of what is actually at risk.
	MIBTree string

	// allowNoFiles accepts a MIB source tree that holds only links or empty
	// directories. Set for the safety copy a restore takes: whatever it is about
	// to delete is worth keeping.
	allowNoFiles bool
}

// Result reports what a completed backup produced.
type Result struct {
	// Dir is the backup directory.
	Dir string
	// Manifest describes everything the directory holds.
	Manifest *Manifest
	// Downtime is how long the stack was stopped for.
	Downtime time.Duration
}

// NotRestartedError reports a backup that is complete although services it
// stopped did not start again.
type NotRestartedError struct {
	// Dir is the complete backup.
	Dir string
	// Services are the ones that are down.
	Services []string
	// Err is the failure of the start, nil when the start succeeded and the
	// services exited afterwards.
	Err error
}

func (e *NotRestartedError) Error() string {
	msg := "backup: the backup is complete: " + e.Dir + "; but these services did not start again and are down: " +
		strings.Join(e.Services, ", ")
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *NotRestartedError) Unwrap() error { return e.Err }

// RestartUnverifiedError reports a backup that is complete although the runtime
// did not tell whether the services it stopped run again.
type RestartUnverifiedError struct {
	// Dir is the complete backup.
	Dir string
	// Services are the ones whose state is unknown.
	Services []string
	// StartErr is the failure of the start itself, nil when it succeeded.
	StartErr error
	// Err is the failure of the state query.
	Err error
}

func (e *RestartUnverifiedError) Error() string {
	msg := "backup: the backup is complete: " + e.Dir + "; but the state of these services is not verified after the restart: " +
		strings.Join(e.Services, ", ") + ": " + e.Err.Error()
	if e.StartErr != nil {
		msg += "; the start failed: " + e.StartErr.Error()
	}
	return msg
}

func (e *RestartUnverifiedError) Unwrap() []error {
	if e.StartErr == nil {
		return []error{e.Err}
	}
	return []error{e.Err, e.StartErr}
}

// backupPlan is the resolved, checked shape of a backup, computed before
// anything is created or stopped.
type backupPlan struct {
	components []Component
	volumes    []volumeTarget
	tree       *TreeLocation
	treeState  treeState
	dir        string
	name       string
}

type volumeTarget struct {
	component Component
	logical   string
	docker    string
}

// Backup stops the stack, copies its data at rest and starts again exactly what
// was running.
//
// Everything that can fail is proved first: the compose project's ownership,
// every volume's label, and the MIB source tree's location and contents, so a
// problem never takes the stack down for nothing.
//
// A NotRestartedError means that the backup is complete but services are down,
// a RestartUnverifiedError that it is complete but their state is unknown.
func (s *Service) Backup(ctx context.Context, opts Options) (*Result, error) {
	plan, err := s.planBackup(ctx, opts)
	if err != nil {
		return nil, err
	}

	s.info("project:    %s", s.cfg.Project)
	s.info("compose:    %s", s.cfg.ComposeFile)
	s.info("components: %s", componentNames(plan.components))
	s.info("destination: %s", plan.dir)

	outputRoot, err := Ensure("backup destination parent", filepath.Dir(plan.dir))
	if err != nil {
		return nil, err
	}
	// Closing a root handle releases a descriptor; it cannot affect what was
	// written through it.
	defer func() { _ = outputRoot.Close() }()

	dst, err := Create("backup destination", plan.dir)
	if err != nil {
		return nil, err
	}
	// a root is a directory handle; closing it cannot affect what was written through it.
	defer func() { _ = dst.Close() }()
	s.announce(dst)

	// The logical export reads the web UI over HTTP, so it has to happen while
	// the stack is still up — before runBackup stops anything.
	logical := s.exportLogical(ctx, dst)

	manifest, downtime, restartErr, err := s.runBackup(ctx, plan, dst, opts.KeepStopped)
	if err != nil {
		return nil, err
	}
	manifest.Logical = logical

	encoded, err := encodeManifest(manifest)
	if err != nil {
		return nil, err
	}
	if writeFileErr := dst.WriteFile(ManifestFile, encoded, 0o644); writeFileErr != nil {
		return nil, writeFileErr
	}
	if writeChecksumsErr := writeChecksums(dst); writeChecksumsErr != nil {
		return nil, writeChecksumsErr
	}

	total, err := dst.SizeOf(".")
	if err != nil {
		return nil, err
	}
	s.rule()
	s.info("backup complete: %s", plan.dir)
	s.info("  consistency: %s (stack stopped during the copy)", ConsistencyCold)
	s.info("  components:  %s", componentNames(plan.components))
	s.info("  downtime:    %s", downtime.Round(time.Millisecond))
	s.info("  total size:  %s", humanBytes(total))
	s.rule()

	if restartErr != nil {
		return nil, restartErr
	}
	return &Result{Dir: plan.dir, Manifest: manifest, Downtime: downtime}, nil
}

// planBackup resolves and proves everything the backup depends on, before any
// output exists and before anything is stopped.
func (s *Service) planBackup(ctx context.Context, opts Options) (*backupPlan, error) {
	components, err := selectComponents(AllComponents(), opts.Only, opts.Skip)
	if err != nil {
		return nil, err
	}
	if assertProjectOwnershipErr := s.assertProjectOwnership(ctx); assertProjectOwnershipErr != nil {
		return nil, assertProjectOwnershipErr
	}

	plan := &backupPlan{components: components}
	for _, c := range components {
		volume := s.volumeFor(c)
		if volume == "" {
			continue
		}
		if assertVolumeOwnedErr := s.assertVolumeOwned(ctx, volume); assertVolumeOwnedErr != nil {
			return nil, assertVolumeOwnedErr
		}
		plan.volumes = append(plan.volumes, volumeTarget{component: c, logical: c.Volume(), docker: volume})
	}
	s.reportUnmanagedVolumes(ctx)

	if slices.Contains(components, ComponentMIBs) {
		loc, resolveErr := s.treeResolver().resolve(ctx, opts.MIBTree)
		switch {
		case resolveErr == nil:
			state, inspectErr := inspectTree(loc)
			if inspectErr != nil {
				return nil, inspectErr
			}
			if state.empty(opts.allowNoFiles) {
				return nil, &EmptyTreeError{Dir: loc.Dir}
			}
			plan.tree, plan.treeState = &loc, state
			s.info("mib tree:   %s (%d files, %s)", loc.Dir, state.Files, loc.Origin)

		case isTreeNotMounted(resolveErr):
			// No MIB mount: the modules are in a volume already backed up; an ambiguous mount stays fatal.
			s.info("mib tree:   not mounted; MIB sources live in the %s volume and are covered by it",
				ComponentPoller.Volume())
			components = withoutComponent(components, ComponentMIBs)
			plan.components = components

		default:
			return nil, resolveErr
		}
	}

	plan.name = opts.Name
	if plan.name == "" {
		plan.name = "netmon-" + s.cfg.Now().UTC().Format("20060102T150405Z")
	}
	if !validName(plan.name) {
		return nil, &InvalidNameError{Kind: "backup", Name: plan.name}
	}
	output := opts.OutputDir
	if output == "" {
		output = s.DefaultBackupDir()
	}
	resolved, err := ResolveDir("backup destination", output)
	if err != nil {
		return nil, err
	}
	plan.dir = filepath.Join(resolved, plan.name)
	return plan, nil
}

// runBackup does the stopped-window work and starts the services it stopped again on every exit path.
// The first error is set when the copy succeeded but services are down or their state is unknown.
func (s *Service) runBackup(ctx context.Context, plan *backupPlan, dst *Root, keepStopped bool) (*Manifest, time.Duration, error, error) {
	active, restarting, err := s.cfg.Docker.ActiveServices(ctx)
	if err != nil {
		return nil, 0, nil, err
	}
	if len(restarting) > 0 {
		// The check after the restart can meet a crash loop while it runs.
		s.warn("these services were already restarting before the backup: %s", strings.Join(restarting, ", "))
	}

	var restartErr error
	var downtime time.Duration
	stopped := s.cfg.Now()
	restarted := false
	restart := func() {
		if restarted {
			return
		}
		restarted = true
		downtime = s.cfg.Now().Sub(stopped)
		if keepStopped {
			s.warn("--keep-stopped: leaving the stack stopped")
			return
		}
		if len(active) == 0 {
			return
		}
		s.info("starting services again: %s", strings.Join(active, ", "))
		// Deliberately detached from ctx: an interrupted or timed-out backup
		// must still put the stack back, and a canceled context would cancel
		// the very command that does it.
		restartCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		startServicesErr := s.cfg.Docker.StartServices(restartCtx, active)
		downtime = s.cfg.Now().Sub(stopped)
		if startServicesErr != nil {
			s.warn("could not start services again: %v", startServicesErr)
		}
		restartErr = s.checkRestarted(ctx, plan.dir, active, startServicesErr)
	}
	// Registered before the stop, which can fail with some services already down.
	defer restart()

	if len(active) > 0 {
		s.info("stopping services for a consistent copy: %s", strings.Join(active, ", "))
		if stopServicesErr := s.cfg.Docker.StopServices(ctx, active); stopServicesErr != nil {
			return nil, 0, nil, stopServicesErr
		}
	} else {
		s.info("no running services; copying data as it is")
	}

	manifest, err := s.copyAll(ctx, plan, dst)
	restart()
	if err != nil {
		return nil, downtime, nil, err
	}

	if fillManifestErr := s.fillManifest(ctx, manifest); fillManifestErr != nil {
		return nil, downtime, nil, fillManifestErr
	}
	return manifest, downtime, restartErr, nil
}

// checkRestarted reports which of the wanted services do not run after a start,
// or that the runtime did not tell. The start returns before a service can fail
// on its own, so the check comes RestartWait later.
func (s *Service) checkRestarted(ctx context.Context, dir string, wanted []string, startErr error) error {
	time.Sleep(s.cfg.RestartWait)
	// Detached like the start itself, whose own time may be used up.
	queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	running, err := s.cfg.Docker.RunningServices(queryCtx)
	if err != nil {
		s.warn("could not verify that these services run again: %s: %v", strings.Join(wanted, ", "), err)
		return &RestartUnverifiedError{Dir: dir, Services: wanted, StartErr: startErr, Err: err}
	}
	var down []string
	for _, name := range wanted {
		if !slices.Contains(running, name) {
			down = append(down, name)
		}
	}
	if len(down) == 0 {
		return nil
	}
	s.warn("these services are down after the restart: %s", strings.Join(down, ", "))
	return &NotRestartedError{Dir: dir, Services: down, Err: startErr}
}

// copyAll writes every member of the backup while the stack is stopped.
func (s *Service) copyAll(ctx context.Context, plan *backupPlan, dst *Root) (*Manifest, error) {
	manifest := &Manifest{
		SchemaVersion: ManifestSchema,
		BackupName:    plan.name,
		CreatedAt:     s.cfg.Now().UTC().Format("2006-01-02T15:04:05Z"),
		CreatedBy:     s.cfg.CreatedBy,
		Tool:          ToolName,
		Consistency:   ConsistencyCold,
		Components:    plan.components,
		Logical:       LogicalInfo{Status: logicalSkipped, Counts: map[string]int{}},
	}

	if len(plan.volumes) > 0 {
		if err := dst.MkdirAll("volumes", 0o755); err != nil {
			return nil, err
		}
	}
	for _, target := range plan.volumes {
		info, err := s.copyVolume(ctx, dst, target)
		if err != nil {
			return nil, err
		}
		manifest.Volumes = append(manifest.Volumes, info)
	}

	if plan.tree != nil {
		info, err := s.copyTree(dst, plan)
		if err != nil {
			return nil, err
		}
		manifest.Trees = append(manifest.Trees, info)
	}

	files, err := s.copyConfigFiles(dst, slices.Contains(plan.components, ComponentConfig))
	if err != nil {
		return nil, err
	}
	manifest.ConfigFiles = files
	return manifest, nil
}

// copyVolume streams one Docker volume into the backup as a compressed member named after its component.
func (s *Service) copyVolume(ctx context.Context, dst *Root, target volumeTarget) (VolumeInfo, error) {
	member := "volumes/" + string(target.component) + ".tar.gz"
	s.info("archiving %s -> %s", target.docker, member)

	bytesWritten, sum, err := writeMember(dst, member, func(w io.Writer) error {
		return s.cfg.Docker.ExportVolume(ctx, target.docker, w)
	})
	if err != nil {
		return VolumeInfo{}, err
	}
	entries, err := countMemberEntries(dst, member)
	if err != nil {
		return VolumeInfo{}, &MemberError{Member: member, Check: "readback", Err: err}
	}
	s.info("  %d entries, %s compressed", entries, humanBytes(bytesWritten))

	return VolumeInfo{
		Component:     target.component,
		ComposeVolume: target.logical,
		DockerVolume:  target.docker,
		Member:        member,
		Bytes:         bytesWritten,
		Entries:       entries,
		SHA256:        sum,
	}, nil
}

// copyTree streams the MIB source tree into the backup as its own member, recorded in trees[].
func (s *Service) copyTree(dst *Root, plan *backupPlan) (TreeInfo, error) {
	src, base, err := treeRoot(*plan.tree)
	if err != nil {
		return TreeInfo{}, err
	}
	// a root is a directory handle; closing it cannot affect what was read through it.
	defer func() { _ = src.Close() }()
	s.announce(src)

	member := "trees/mibs.tar.gz"
	if mkdirAllErr := dst.MkdirAll("trees", 0o755); mkdirAllErr != nil {
		return TreeInfo{}, mkdirAllErr
	}
	s.info("archiving %s -> %s", plan.tree.Dir, member)

	var entries int
	bytesWritten, sum, err := writeMember(dst, member, func(w io.Writer) error {
		n, writeTreeErr := WriteTree(src, base, w)
		entries = n
		return writeTreeErr
	})
	if err != nil {
		return TreeInfo{}, err
	}
	readback, err := countMemberEntries(dst, member)
	if err != nil {
		return TreeInfo{}, &MemberError{Member: member, Check: "readback", Err: err}
	}
	if readback != entries {
		return TreeInfo{}, &MemberError{
			Member: member, Check: "entry count",
			Expected: itoa(entries), Actual: itoa(readback),
		}
	}
	s.info("  %d entries, %d files, %s compressed", entries, plan.treeState.Files, humanBytes(bytesWritten))

	return TreeInfo{
		Component:   ComponentMIBs,
		SourcePath:  plan.tree.Dir,
		MountTarget: plan.tree.MountTarget,
		Member:      member,
		Bytes:       bytesWritten,
		Entries:     entries,
		Files:       plan.treeState.Files,
		SourceBytes: plan.treeState.Bytes,
		SHA256:      sum,
	}, nil
}

// copyConfigFiles copies the bind-mounted repository files; reference files are never restorable.
func (s *Service) copyConfigFiles(dst *Root, restorable bool) ([]ConfigInfo, error) {
	src, err := Open("repository config", s.cfg.RepoRoot)
	if err != nil {
		return nil, err
	}
	// a root is a directory handle; closing it cannot affect what was read through it.
	defer func() { _ = src.Close() }()

	if mkdirAllErr := dst.MkdirAll("config/reference", 0o755); mkdirAllErr != nil {
		return nil, mkdirAllErr
	}

	var recorded []ConfigInfo
	for _, name := range ConfigFiles() {
		info, err := s.copyOneConfigFile(src, dst, "config/"+name, name, restorable)
		if err != nil {
			return nil, err
		}
		if info != nil {
			recorded = append(recorded, *info)
		}
	}
	for _, name := range ReferenceFiles() {
		if _, err := s.copyOneConfigFile(src, dst, "config/reference/"+name, name, false); err != nil {
			return nil, err
		}
	}
	return recorded, nil
}

func (s *Service) copyOneConfigFile(src, dst *Root, member, name string, restorable bool) (*ConfigInfo, error) {
	data, err := src.ReadFile(name)
	if err != nil {
		if isNotExist(err) {
			s.warn("config file missing, not backed up: %s", name)
			return nil, nil
		}
		return nil, err
	}
	if writeFileErr := dst.WriteFile(member, data, 0o644); writeFileErr != nil {
		return nil, writeFileErr
	}
	sum, _, err := digestFile(dst, member)
	if err != nil {
		return nil, err
	}
	return &ConfigInfo{Path: name, SHA256: sum, Restorable: restorable}, nil
}

// fillManifest records the deployment shape the backup was taken from. It runs
// after the stack is back up, because none of it needs the stack to be down.
func (s *Service) fillManifest(ctx context.Context, m *Manifest) error {
	volumes, err := s.cfg.Docker.ComposeVolumes(ctx)
	if err != nil {
		return err
	}
	services, err := s.cfg.Docker.ComposeServices(ctx)
	if err != nil {
		return err
	}
	for _, svc := range services {
		id, imageIDErr := s.cfg.Docker.ImageID(ctx, svc.Image)
		if imageIDErr != nil {
			return imageIDErr
		}
		m.Images = append(m.Images, ImageInfo{Service: svc.Name, Image: svc.Image, ImageID: id})
	}
	sum, err := s.composeFileDigest()
	if err != nil {
		return err
	}
	m.Compose = ComposeInfo{
		Project:    s.cfg.Project,
		File:       filepath.Base(s.cfg.ComposeFile),
		FileSHA256: sum,
		Volumes:    volumes,
	}
	versions, err := s.cfg.Docker.Versions(ctx)
	if err != nil {
		return err
	}
	m.Host = HostInfo{DockerVersion: versions.Docker, ComposeVersion: versions.Compose}
	return nil
}

func (s *Service) composeFileDigest() (string, error) {
	dir, base := filepath.Split(s.cfg.ComposeFile)
	root, err := Open("compose file directory", strings.TrimSuffix(dir, string(filepath.Separator)))
	if err != nil {
		return "", err
	}
	// a root is a directory handle; closing it cannot affect what was read through it.
	defer func() { _ = root.Close() }()
	sum, _, err := digestFile(root, base)
	return sum, err
}
