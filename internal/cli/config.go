package cli

import (
	"bytes"
	"context"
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

// statLink asks the kernel to follow a link. A test replaces it.
var statLink = os.Stat

// writeExport writes an export to path. A regular file is replaced as a whole,
// so it has exportFileMode from its first byte and a failed write keeps the old
// one. Anything else, such as a pipe or /dev/stdout, is written through.
func writeExport(path string, content io.Reader) error {
	target, replace, err := exportTarget(path)
	if err != nil {
		return exportPathError(path, err)
	}
	if !replace {
		return writeThrough(path, content)
	}
	return exportPathError(path, replaceExport(target, content))
}

// exportTarget follows the symbolic links of path to the file they name, and
// reports whether that file can be replaced: it is a regular file or absent,
// and it is not reached through an open descriptor.
func exportTarget(path string) (target string, replace bool, err error) {
	target = path
	for range maxExportLinks {
		dir, name := filepath.Split(target)
		if name == "" || isDescriptorDir(dir) {
			// A path that ends in a slash names a directory: opening it gives
			// the error to report.
			return path, false, nil
		}
		if isRefusedLink(dir, name) {
			return "", false, errExportLink
		}

		info, statErr := os.Lstat(target)
		if errors.Is(statErr, fs.ErrNotExist) {
			return target, true, nil
		}
		if statErr != nil {
			return "", false, statErr
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return target, info.Mode().IsRegular(), nil
		}
		if followErr := mayFollow(dir, name); followErr != nil {
			return "", false, followErr
		}

		link, linkErr := os.Readlink(target)
		if linkErr != nil {
			return "", false, linkErr
		}
		describes := describesItsTarget(dir, link, info.Size())
		if !filepath.IsAbs(link) {
			// Not filepath.Join: it would drop a ".." that follows a link.
			link = dir + link
		}
		if describes && !leadToTheSameFile(target, link) {
			return "", false, errExportLink
		}
		target = link
	}
	return "", false, &fs.PathError{Op: "open", Path: path, Err: syscall.ELOOP}
}

// mayFollow returns the error with which the kernel refuses to follow the link
// name in dir, for example because of fs.protected_symlinks. The kernel decides
// about this link before any behind it. exportTarget itself finds what is wrong
// behind it: a missing file, a file in place of a directory, too many links.
func mayFollow(dir, name string) error {
	// The links in dir count towards the kernel's limit, and beyond it the
	// kernel does not reach name.
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	_, err = statLink(filepath.Join(resolved, name))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
		return nil
	}
	return err
}

// isDescriptorDir reports whether the entries of dir are the open descriptors
// of a process, as in /dev/fd and /proc/self/fd. A directory reached through a
// descriptor or through /proc/self/cwd is an ordinary one.
func isDescriptorDir(dir string) bool {
	resolved, err := filepath.EvalSymlinks(dir)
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
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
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

// describesItsTarget reports whether a link in dir can be one of /proc, which
// opens an object and has a text that only describes it. The walk alone follows
// any other link: a lookup of it would follow the whole chain behind it.
func describesItsTarget(dir, text string, size int64) bool {
	if size != int64(len(text)) {
		// The size of an ordinary link is the length of its text. This also
		// finds a /proc that is mounted elsewhere.
		return true
	}
	resolved, err := filepath.EvalSymlinks(dir)
	return err != nil || strings.HasPrefix(resolved, "/proc/") || filepath.Base(resolved) == "map_files"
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

// writeThrough writes content to something that cannot be replaced.
func writeThrough(path string, content io.Reader) error {
	// path is the file the operator named on the command line.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, exportFileMode) // #nosec G304 -- the export file named on the command line
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// replaceExport writes content beside target and renames it into place.
func replaceExport(target string, content io.Reader) error {
	// A rename would also replace a file its owner made read-only.
	existing, err := os.OpenFile(target, os.O_WRONLY, 0) // #nosec G304 -- the export file named on the command line
	if err == nil {
		err = existing.Close()
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// CreateTemp gives the file mode 0600 at most.
	dir, _ := filepath.Split(target)
	if dir == "" {
		dir = "." // CreateTemp takes "" as the system's temporary directory
	}
	temp, err := os.CreateTemp(dir, ".netmon-export-*")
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
		err = os.Rename(temp.Name(), target)
	}
	if err != nil {
		// The write error is the one to report.
		_ = os.Remove(temp.Name())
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
	if op == "lstat" || op == "stat" || op == "readlink" {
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
