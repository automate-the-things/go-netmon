package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jeremyhahn/go-netmon/pkg/client"
)

// ConfigCommandTimeout is how long a configuration command waits by default.
//
// It is far longer than the timeout every other command uses because importing
// a bundle re-parses every MIB module it carries, which for a full catalog is
// minutes rather than seconds. An explicit --timeout still wins: this is the
// default, not a floor.
const ConfigCommandTimeout = 15 * time.Minute

// TerminalOutputError reports an export that would have written a compressed
// archive to a terminal.
type TerminalOutputError struct{}

func (e *TerminalOutputError) Error() string {
	return "netmon: the export bundle is a compressed archive and would corrupt this " +
		"terminal; write it to a file with --output, pipe it somewhere, or use " +
		"--document to print the configuration document instead"
}

// ConfigFileError reports a configuration file that could not be read or written.
type ConfigFileError struct {
	Op   string
	Path string
	Err  error
}

func (e *ConfigFileError) Error() string {
	return "netmon: " + e.Op + " " + strconv.Quote(e.Path) + ": " + e.Err.Error()
}

func (e *ConfigFileError) Unwrap() error { return e.Err }

// newConfigCommand builds the "netmon config" subtree.
func newConfigCommand(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Export and import the whole configuration",
		Long: "Move a go-netmon instance's configuration — its devices, profiles, MIB\n" +
			"assignments and every per-assignment filter — between instances, or keep\n" +
			"a reviewable copy of it.\n\n" +
			"An export is a self-contained bundle: one JSON document plus the MIB\n" +
			"source files the configuration references, so importing it onto an empty\n" +
			"instance needs nothing else.\n\n" +
			"An import replaces. Anything the file does not contain is deleted, so it\n" +
			"is a dry run unless you pass --yes.",
	}

	cmd.AddCommand(
		newConfigExportCommand(env),
		newConfigImportCommand(env),
	)
	return cmd
}

func newConfigExportCommand(env *Env) *cobra.Command {
	var (
		output     string
		document   bool
		referenced bool
	)

	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write this instance's configuration",
		Long: "Write the whole configuration to stdout, or to a file with --output.\n\n" +
			"By default the output is a bundle: a gzipped tar holding config.json and\n" +
			"the MIB source files the configuration references. That is what restores\n" +
			"onto a fresh instance without the MIBs being imported by hand first.\n\n" +
			"--document prints config.json alone. It is the artifact to read, diff and\n" +
			"attach to a change request; it cannot restore onto an instance that does\n" +
			"not already hold every module it names.\n\n" +
			"The document contains SNMP community strings in clear. Treat an export as\n" +
			"a credential.\n\n" +
			"Examples:\n" +
			"  netmon config export > netmon-config.tar.gz\n" +
			"  netmon config export --output netmon-config.tar.gz\n" +
			"  netmon config export --document | jq '.devices[].name'",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output == "" && !document && writerIsTerminal(env.Out) {
				return &TerminalOutputError{}
			}

			ctx, cancel := withTimeout(context.Background(), configTimeout(cmd, env.Opts))
			defer cancel()

			api, err := env.Client()
			if err != nil {
				return err
			}
			body, err := api.ExportConfigBundle(ctx, client.ConfigExportOptions{
				DocumentOnly:       document,
				ReferencedMIBsOnly: referenced,
			})
			if err != nil {
				return err
			}

			if output == "" {
				_, writeErr := env.Out.Write(body)
				return writeErr
			}

			// An export carries community strings, so it is written for its
			// owner only rather than with the process umask.
			if err := writeExport(output, bytes.NewReader(body)); err != nil {
				return &ConfigFileError{Op: "write", Path: output, Err: err}
			}
			return env.reportExport(output, len(body))
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "",
		"write to this file instead of stdout")
	cmd.Flags().BoolVar(&document, "document", false,
		"print config.json alone instead of a bundle")
	cmd.Flags().BoolVar(&referenced, "referenced-mibs", false,
		"carry only the MIB modules some device or profile assigns")
	return cmd
}

// reportExport confirms a file the export wrote.
func (e *Env) reportExport(path string, size int) error {
	if e.Opts.JSON {
		return writeJSON(e.Out, changeReport{Action: "exported", Kind: "config", Ref: path})
	}
	fmt.Fprintf(e.Out, "Wrote %s (%d bytes)\n", path, size)
	return nil
}

// exportFileMode lets only the owner read an export.
const exportFileMode = 0o600

// maxExportLinks bounds the symbolic links followed from --output.
const maxExportLinks = 40

// errExportLink refuses a link that names no path at which an export can be
// replaced, such as /proc/self/exe.
var errExportLink = errors.New("the link does not give the path of the file it opens")

// openExport opens the file an export goes to. A test replaces it.
var openExport = os.OpenFile

// exportPath is the path given with --output and the file it led to when its
// symbolic links were read. The kernel opens given itself, and the export goes
// only to the file it opened: target is no more than a name for that file.
type exportPath struct {
	given string
	// later is a link further on in a long chain, from which the kernel can
	// open a path that has more links than it follows in one lookup.
	later  string
	target string
	// info describes target, and is nil if there is no such file.
	info fs.FileInfo
	// replace reports whether target can be replaced: it is a regular file or
	// absent, and it is not reached through an open descriptor.
	replace bool
}

// writeExport writes an export to path. A regular file is replaced as a whole,
// so it has exportFileMode from its first byte and a failed write keeps the old
// one. Anything else, such as a pipe or /dev/stdout, is written through.
func writeExport(path string, content io.Reader) error {
	export, err := findExport(path)
	if err != nil {
		return exportPathError(path, err)
	}
	if !export.replace {
		return exportPathError(path, export.writeThrough(content))
	}
	return exportPathError(path, export.replaceWith(content))
}

// findExport reads the symbolic links of path up to the file they name.
func findExport(path string) (*exportPath, error) {
	export := &exportPath{given: path, target: path}
	followed := true
	for links := range maxExportLinks {
		dir, name := filepath.Split(export.target)
		if name == "" {
			// A path that ends in a slash names a directory: opening it gives
			// the error to report.
			return export, nil
		}
		if isDescriptorDir(dir) {
			if info, err := os.Stat(export.target); err == nil {
				export.info = info
			}
			return export, nil
		}
		if isRefusedLink(dir, name) {
			return nil, errExportLink
		}

		info, err := os.Lstat(export.target)
		if errors.Is(err, fs.ErrNotExist) {
			export.replace = true
			return export, nil
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			export.info, export.replace = info, info.Mode().IsRegular()
			return export, nil
		}

		if links == maxExportLinks/2 && followed {
			export.later = export.target
		}
		followed = followed && followsLinksIn(dir)

		link, err := os.Readlink(export.target)
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(link) {
			// Not filepath.Join: it would drop a ".." that follows a link.
			link = dir + link
		}
		export.target = link
	}
	return nil, &fs.PathError{Op: "open", Path: path, Err: syscall.ELOOP}
}

// followsLinksIn reports whether the kernel follows every link in dir, whoever
// made it, to the path its text gives. It does not in a sticky directory that
// all can write to, nor in /proc.
func followsLinksIn(dir string) bool {
	resolved, err := resolveDir(dir)
	if err != nil || strings.HasPrefix(resolved, "/proc/") {
		return false
	}
	info, err := os.Stat(resolved)
	return err == nil && (info.Mode()&fs.ModeSticky == 0 || info.Mode()&0o002 == 0)
}

// resolveDir returns the path of dir without symbolic links. A relative dir is
// taken from the working directory, which can be one of /proc.
func resolveDir(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		if working, err := os.Getwd(); err == nil {
			// Not filepath.Join: it would drop a ".." that follows a link.
			dir = working + string(filepath.Separator) + dir
		}
	}
	return filepath.EvalSymlinks(dir)
}

// isDescriptorDir reports whether the entries of dir are the open descriptors
// of a process, as in /dev/fd and /proc/self/fd. A directory reached through a
// descriptor or through /proc/self/cwd is an ordinary one.
func isDescriptorDir(dir string) bool {
	resolved, err := resolveDir(dir)
	if err != nil {
		// Opening the file reports what is wrong with its directory.
		return false
	}
	return matchesAny(resolved, "/dev/fd", "/proc/*/fd", "/proc/*/task/*/fd")
}

// isRefusedLink reports whether name in dir is the program of a process, or
// dir is reached through a link whose text gives another directory or none.
func isRefusedLink(dir, name string) bool {
	if dir == "" {
		dir = "."
	}
	resolved, err := resolveDir(dir)
	if err != nil {
		// A directory that exists although its links give no path is a deleted
		// one. Opening the file reports any other error.
		_, statErr := os.Stat(dir)
		return statErr == nil
	}
	if name == "exe" && matchesAny(resolved, "/proc/*", "/proc/*/task/*") {
		return true
	}
	return !leadToTheSameFile(dir, resolved)
}

// leadToTheSameFile reports whether link and text, the path its text gives,
// lead to the same file, or both to none. They can differ for a link in /proc:
// it opens an object, and its text only describes that object.
func leadToTheSameFile(link, text string) bool {
	linkInfo, linkErr := os.Stat(link)
	textInfo, textErr := os.Stat(text)
	if linkErr != nil || textErr != nil {
		return errors.Is(linkErr, fs.ErrNotExist) && errors.Is(textErr, fs.ErrNotExist)
	}
	return os.SameFile(linkInfo, textInfo)
}

// matchesAny reports whether path matches one of the patterns.
func matchesAny(path string, patterns ...string) bool {
	for _, pattern := range patterns {
		if match, err := filepath.Match(pattern, path); err == nil && match {
			return true
		}
	}
	return false
}

// open lets the kernel follow the path. Its error is the one of the export.
func (e *exportPath) open(flag int) (*os.File, error) {
	file, err := openExport(e.given, flag, exportFileMode)
	if errors.Is(err, syscall.ELOOP) && e.later != "" {
		file, err = openExport(e.later, flag, exportFileMode)
	}
	return file, err
}

// writeThrough writes content to something that cannot be replaced.
func (e *exportPath) writeThrough(content io.Reader) error {
	file, err := e.open(os.O_WRONLY | os.O_CREATE)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err == nil && !os.SameFile(info, e.info) {
		err = errExportLink
	}
	if err == nil && info.Mode().IsRegular() {
		err = file.Truncate(0)
	}
	if err == nil {
		_, err = io.Copy(file, content)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// replaceWith writes content beside the target and renames it into place.
func (e *exportPath) replaceWith(content io.Reader) error {
	// A rename would also replace a file its owner made read-only.
	opened, err := e.open(os.O_WRONLY)
	created := false
	if errors.Is(err, fs.ErrNotExist) {
		if e.target == e.given {
			// There is no link that the kernel has to follow.
			return e.replaceOpened(nil, content)
		}
		opened, err = e.open(os.O_WRONLY | os.O_CREATE)
		created = true
	}
	if err != nil {
		return err
	}
	defer func() { _ = opened.Close() }()

	err = e.replaceOpened(opened, content)
	if err != nil && created {
		removeCreated(e.given, opened)
	}
	return err
}

// replaceOpened replaces the target if it is the opened file. A nil file stands
// for one that does not exist, and then the target must not either. The directory stays open, so that the
// comparison and the rename act in the same one.
func (e *exportPath) replaceOpened(opened *os.File, content io.Reader) error {
	dir, name, err := openParent(e.target)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()

	if opened == nil {
		if _, err = dir.Lstat(name); err == nil {
			return &fs.PathError{Op: "open", Path: e.target, Err: syscall.EEXIST}
		}
	} else if !isFileIn(dir, name, opened) {
		return errExportLink
	}
	return replaceIn(dir, name, content)
}

// openParent opens the directory of path and returns the name of path in it.
func openParent(path string) (*os.Root, string, error) {
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	return root, name, err
}

// isFileIn reports whether name in dir is the opened file, and not a link.
func isFileIn(dir *os.Root, name string, opened *os.File) bool {
	info, err := dir.Lstat(name)
	if err != nil {
		return false
	}
	openedInfo, err := opened.Stat()
	return err == nil && info.Mode().IsRegular() && os.SameFile(info, openedInfo)
}

// removeCreated removes the empty file that opening path created. It reads the
// links again: they can have changed before the file was created.
func removeCreated(path string, created *os.File) {
	export, err := findExport(path)
	if err != nil || export.info == nil || export.info.Size() != 0 {
		return
	}
	dir, name, err := openParent(export.target)
	if err != nil {
		return
	}
	defer func() { _ = dir.Close() }()
	if isFileIn(dir, name, created) {
		// The error of the export is the one to report.
		_ = dir.Remove(name)
	}
}

// replaceIn writes content to a new file in dir and renames it to name.
func replaceIn(dir *os.Root, name string, content io.Reader) error {
	tempName := ".netmon-export-" + rand.Text()
	temp, err := dir.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, exportFileMode)
	if err != nil {
		return err
	}
	_, err = io.Copy(temp, content)
	if err == nil {
		err = temp.Chmod(exportFileMode)
	}
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = dir.Rename(tempName, name)
	}
	if err != nil {
		// The write error is the one to report.
		_ = dir.Remove(tempName)
	}
	return err
}

// exportPathError names the file the operator asked for instead of the
// temporary file or the directory that failed.
func exportPathError(path string, err error) error {
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		return err
	}
	op := pathErr.Op
	switch op {
	case "lstat", "readlink", "openat":
		op = "open"
	}
	return &fs.PathError{Op: op, Path: path, Err: pathErr.Err}
}

func newConfigImportCommand(env *Env) *cobra.Command {
	var yes bool

	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Replace this instance's configuration",
		Long: "Read a configuration bundle or document and make this instance match it.\n\n" +
			"This replaces rather than merges: a device, profile or MIB assignment the\n" +
			"file does not contain is deleted. Nothing is changed unless you pass\n" +
			"--yes; without it the command prints exactly what it would add, change\n" +
			"and delete, and exits.\n\n" +
			"Applying saves the configuration it replaces first and prints where, so a\n" +
			"wrong import can be undone by importing that file back.\n\n" +
			"MIB modules are never deleted by an import. A bundle's modules are\n" +
			"imported or refreshed before any assignment refers to them; a module the\n" +
			"file needs but neither carries nor finds here fails the whole import and\n" +
			"names the module.\n\n" +
			"Read the file from stdin with -.\n\n" +
			"Examples:\n" +
			"  netmon config import netmon-config.tar.gz\n" +
			"  netmon config import netmon-config.tar.gz --yes\n" +
			"  netmon config export --server old | netmon config import - --server new",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			bundle, err := env.readConfigFile(args[0])
			if err != nil {
				return err
			}

			ctx, cancel := withTimeout(context.Background(), configTimeout(cmd, env.Opts))
			defer cancel()

			api, err := env.Client()
			if err != nil {
				return err
			}
			report, err := api.ImportConfigBundle(ctx, bundle, client.ConfigImportOptions{Apply: yes})
			if err != nil {
				return err
			}

			if env.Opts.JSON {
				return writeJSON(env.Out, report)
			}
			renderImportReport(env.Out, report)
			return nil
		},
	}

	cmd.Flags().BoolVar(&yes, "yes", false,
		"apply the import; without it nothing is changed")
	return cmd
}

// readConfigFile reads the bundle or document to import, from a path or stdin.
func (e *Env) readConfigFile(path string) ([]byte, error) {
	if path == "-" {
		data, err := io.ReadAll(e.in())
		if err != nil {
			return nil, &ConfigFileError{Op: "read", Path: "stdin", Err: err}
		}
		return data, nil
	}

	// path is the file the operator named on the command line.
	data, err := os.ReadFile(path) // #nosec G304 -- the configuration file named on the command line
	if err != nil {
		return nil, &ConfigFileError{Op: "read", Path: path, Err: err}
	}
	return data, nil
}

// configTimeout returns --timeout if set, else ConfigCommandTimeout.
func configTimeout(cmd *cobra.Command, opts *Options) time.Duration {
	if flag := cmd.Root().PersistentFlags().Lookup("timeout"); flag != nil && flag.Changed {
		return opts.Timeout
	}
	return ConfigCommandTimeout
}

// writerIsTerminal reports whether writing binary output to w would land on a
// terminal. Anything that is not a character device — a file, a pipe, a test's
// buffer — is safe to write an archive to.
func writerIsTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// renderImportReport prints what an import did, or would do.
func renderImportReport(out io.Writer, report *client.ImportReport) {
	if report.Applied {
		fmt.Fprintln(out, "Configuration import — APPLIED")
	} else {
		fmt.Fprintln(out, "Configuration import — DRY RUN, nothing has been changed")
	}
	fmt.Fprintln(out)

	if !report.Changed && len(report.MIBs) == 0 {
		fmt.Fprintln(out, "This instance already matches the file. There is nothing to do.")
		return
	}

	renderMIBChanges(out, report.MIBs)
	renderRecordChanges(out, "Profiles", report.Profiles)
	renderRecordChanges(out, "Devices", report.Devices)

	fmt.Fprintln(out, summarizeCounts(report.Counts))
	if report.Applied {
		if report.SafetyExport != "" {
			fmt.Fprintf(out, "\nThe configuration this replaced was saved to %s\n", report.SafetyExport)
		}
		return
	}
	if report.Changed {
		fmt.Fprintln(out, "\nNothing has been changed. Re-run with --yes to apply.")
	}
}

// renderMIBChanges prints what happens to the MIB catalog. Modules are never
// deleted, so the list only ever grows or refreshes.
func renderMIBChanges(out io.Writer, changes []client.ConfigMIBChange) {
	if len(changes) == 0 {
		return
	}

	fmt.Fprintln(out, "MIB modules")
	table := newTable(out, "  ACTION", "MODULE", "SOURCE")
	for _, change := range changes {
		table.Row("  "+change.Action, change.Module, dash(change.File))
	}
	if err := table.Flush(); err != nil {
		return
	}
	fmt.Fprintln(out)
}

// renderRecordChanges prints one kind of record's changes, deletions first.
func renderRecordChanges(out io.Writer, heading string, changes []client.ConfigChange) {
	if len(changes) == 0 {
		return
	}

	fmt.Fprintln(out, heading)
	for _, change := range changes {
		fmt.Fprintf(out, "  %-7s %s%s\n", change.Action, change.Name, idSuffix(change.ID))
		if change.Detail != "" {
			fmt.Fprintf(out, "            %s\n", change.Detail)
		}
		for _, field := range change.Fields {
			fmt.Fprintf(out, "            %s: %s -> %s\n",
				field.Field, blank(field.From), blank(field.To))
		}
	}
	fmt.Fprintln(out)
}

// idSuffix names a record's stored ID when it has one.
func idSuffix(id int64) string {
	if id == 0 {
		return ""
	}
	return " (id " + strconv.FormatInt(id, 10) + ")"
}

// blank renders an empty side of a field change as something visible, so
// "removed" does not print as trailing whitespace.
func blank(value string) string {
	if value == "" {
		return "(none)"
	}
	return value
}

// summarizeCounts renders the one line an operator confirms an import from.
func summarizeCounts(counts client.ImportCounts) string {
	parts := []string{
		countPhrase(counts.DevicesDeleted, "device", "deleted"),
		countPhrase(counts.DevicesUpdated, "device", "updated"),
		countPhrase(counts.DevicesCreated, "device", "created"),
		countPhrase(counts.ProfilesDeleted, "profile", "deleted"),
		countPhrase(counts.ProfilesUpdated, "profile", "updated"),
		countPhrase(counts.ProfilesCreated, "profile", "created"),
		countPhrase(counts.MIBsImported, "MIB module", "imported"),
		countPhrase(counts.MIBsRefreshed, "MIB module", "refreshed"),
	}

	present := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			present = append(present, part)
		}
	}
	if len(present) == 0 {
		return "No changes."
	}
	return strings.Join(present, ", ") + "."
}

// countPhrase renders one non-zero tally, or nothing.
func countPhrase(count int, noun, verb string) string {
	if count == 0 {
		return ""
	}
	plural := noun
	if count != 1 {
		plural += "s"
	}
	return strconv.Itoa(count) + " " + plural + " " + verb
}
