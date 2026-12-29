// Package loader parses MIB modules and loads their OID metadata into the MIB
// store.
package loader

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/parser"
	"github.com/jeremyhahn/go-netmon/internal/mib/profiles"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

// Loader handles MIB initialization and loading
type Loader struct {
	config         *config.MIBConfig
	storage        *storage.Storage
	parser         *parser.Parser
	profileManager *profiles.Manager

	// revision counts changes this loader made to the store, so consumers can skip rebuilding when unchanged.
	revision atomic.Uint64

	// progress, when set, is told after each module of a bulk load. It is
	// installed by the startup path before Load runs and not touched again, so
	// it needs no synchronization of its own.
	progress mib.LoadProgress

	// storeOID writes one object to the store; tests replace it to make a
	// write fail.
	storeOID func(*mib.OIDMetadata) error

	// partial names the modules whose last store write failed part way. They
	// have no module record, so this is what tells the next load that there are
	// objects to clear. Guarded by loadMu.
	partial map[string]bool

	// files finds a module whose file has another name. Guarded by loadMu.
	files moduleFiles

	// loadMu serializes parsing and the store write: gosmi keeps global state.
	loadMu sync.Mutex
}

// New creates a new MIB loader
func New(cfg *config.MIBConfig) (*Loader, error) {
	// Initialize storage
	store, err := storage.New(cfg.StoragePath)
	if err != nil {
		return nil, &StoreOpenError{Path: cfg.StoragePath, Err: err}
	}

	// Initialize parser with MIB paths
	mibParser := parser.New(cfg.Paths...)
	if err := mibParser.Init(); err != nil {
		// Unwinding a failed construction; the close error adds nothing to the
		// parser error we are about to return.
		_ = store.Close()
		return nil, &ParserInitError{Err: err}
	}

	// Initialize profile manager
	profileMgr := profiles.NewManager(store)

	return &Loader{
		config:         cfg,
		storage:        store,
		storeOID:       store.StoreOID,
		partial:        make(map[string]bool),
		files:          moduleFiles{paths: cfg.Paths},
		parser:         mibParser,
		profileManager: profileMgr,
	}, nil
}

// SetProgress installs a reporter told after each module of a bulk load.
//
// Call it before Load, from the goroutine that will call Load: it is for a
// startup path that has somewhere to report progress to, and a loader already
// serving requests is past the point where anything would listen.
func (l *Loader) SetProgress(p mib.LoadProgress) {
	l.progress = p
}

// report tells the installed reporter, if there is one, that done of total
// modules are through.
func (l *Loader) report(done, total int, module string) {
	if l.progress != nil {
		l.progress(done, total, module)
	}
}

// Load loads all configured MIBs.
//
// The auto-load list is a bootstrap, not a limit: it is what the poller holds
// before it has been told which devices exist. Modules a device turns out to
// need are brought in afterwards by EnsureModule. A stored module whose file has
// changed is parsed again here, in the list or not, because later is too late:
// see EnsureModule.
func (l *Loader) Load() error {
	slog.Info("Loading MIB modules...")

	// Load built-in profiles first
	if err := l.profileManager.LoadBuiltInProfiles(); err != nil {
		return &ProfileLoadError{Err: err}
	}
	slog.Info("Loaded built-in profiles", "profiles", len(l.profileManager.ListProfiles()))

	// At startup a changed file can be detected reliably, so reparse only changed modules.
	modules := slices.Concat(l.config.AutoLoad, l.changedModules())
	for i, moduleName := range modules {
		load := l.EnsureModuleCurrent
		if i >= len(l.config.AutoLoad) {
			load = l.refreshModule
		}
		if err := load(moduleName); err != nil {
			slog.Warn("Failed to load MIB module", "module", moduleName, "error", err)
			// Continue loading other modules
		}
		// Reported for the failures too: an operator watching a start needs to
		// see it moving, and a module that would not parse is still a module
		// this loop is done with.
		l.report(i+1, len(modules), moduleName)
	}

	// Get storage statistics
	oidCount, moduleCount, tableCount, err := l.storage.Count()
	if err != nil {
		return &StoreError{Op: "count stored MIB metadata", Err: err}
	}

	slog.Info("MIB loading complete",
		"oids", oidCount, "modules", moduleCount, "tables", tableCount)

	return nil
}

// changedModules names the stored modules outside auto_load whose file was
// written since they were parsed, and warns about each stored module whose file
// cannot be read. Call it before anything is parsed.
func (l *Loader) changedModules() []string {
	stored, err := l.storage.ListModules()
	if err != nil {
		slog.Warn("Failed to look for changed MIB files", "error", err)
		return nil
	}

	var changed []string
	for _, info := range stored {
		if info.Path == "" {
			continue
		}
		if _, err := os.Stat(info.Path); err != nil {
			slog.Warn("Failed to read the file of a MIB module; keeping its stored objects", "module", info.Name, "error", err)
			continue
		}
		if moduleFileIsNewer(info) {
			changed = append(changed, info.Name)
		}
	}
	if len(changed) == 0 {
		return nil
	}

	l.loadMu.Lock()
	defer l.loadMu.Unlock()

	// An auto_load name can be the module's file name.
	autoLoaded := make(map[string]bool, len(l.config.AutoLoad))
	for _, name := range l.config.AutoLoad {
		if info := l.storedModule(name); info != nil {
			autoLoaded[info.Name] = true
		}
	}
	return slices.DeleteFunc(changed, func(name string) bool { return autoLoaded[name] })
}

// Revision returns a counter that increases every time this loader changes what
// the MIB store holds. It never decreases and is safe to read concurrently.
//
// Two reads returning the same value mean the store's module set is unchanged
// between them, which is all a consumer needs to skip rebuilding state derived
// from it.
func (l *Loader) Revision() uint64 {
	return l.revision.Load()
}

// HasModule reports whether the store holds the module that declares the name
// moduleName. A file name does not count.
func (l *Loader) HasModule(moduleName string) bool {
	_, err := l.storage.GetModule(moduleName)
	return err == nil
}

// EnsureModule loads moduleName unless the store already holds it.
//
// moduleName is the name the module declares, because that is what its objects
// are selected by. A file name is an error here, not a module with no objects.
//
// This is what lets a device poll a MIB that was assigned to it after the
// process started: assignment reaches the poller as a module name, and the
// module's objects have to be in the store before any of them can be selected.
// A module that is already there is left alone — reparsing it would cost tens
// of milliseconds and produce the same objects.
//
// It deliberately does not look at the file on disk. Once this process has
// parsed anything, gosmi holds the outcome for the life of the process and only
// Parser.Reload clears it, so a stale-file check here would reparse into the
// cached result and stamp the store as current — burying the operator's edit
// rather than picking it up. Startup, where the cache is empty, is the one
// place that check is sound: Load makes it for every stored module, and
// EnsureModuleCurrent for one.
func (l *Loader) EnsureModule(moduleName string) error {
	// The common case is a module that is already present, and answering that
	// without the lock is what keeps one slow parse from serializing every
	// other caller's presence check.
	if l.HasModule(moduleName) {
		return nil
	}

	l.loadMu.Lock()
	defer l.loadMu.Unlock()

	// Re-check under the lock: several devices can want the same module at the
	// same moment, and only the first of them should pay to parse it.
	if l.HasModule(moduleName) {
		return nil
	}

	return l.loadDeclared(moduleName)
}

// EnsureModuleCurrent loads moduleName unless the store already holds a copy at
// least as new as the file it was parsed from. It is a startup operation and
// must be called before this process has parsed anything else.
//
// moduleName can also be the name of the module's file, as in auto_load.
//
// The store outlives the process, so unchanged modules are not reparsed on
// restart. A MIB file edited on disk still takes effect on the next start: a
// file written since the parse that produced the stored copy is parsed again.
//
// The precondition is gosmi's: loading a module caches its outcome for the life
// of the process (Parser.Reload undoes that), so once anything has been parsed
// a changed file does not imply a reparse reads it. At startup the cache is
// empty, so the check is sound there.
func (l *Loader) EnsureModuleCurrent(moduleName string) error {
	l.loadMu.Lock()
	defer l.loadMu.Unlock()

	info := l.storedModule(moduleName)
	switch {
	case info == nil:
		return l.loadModule(moduleName)
	case !moduleFileIsNewer(info):
		return nil
	case !l.files.mayDeclare(info.Path, info.Name):
		return l.loadModule(moduleName)
	default:
		return l.reloadModule(info)
	}
}

// refreshModule parses the stored module that declares moduleName again if its
// file has changed. Like EnsureModuleCurrent, it is a startup operation.
func (l *Loader) refreshModule(moduleName string) error {
	l.loadMu.Lock()
	defer l.loadMu.Unlock()

	info, err := l.storage.GetModule(moduleName)
	if err != nil {
		return &ModuleLoadError{Module: moduleName, Op: "look up", Err: err}
	}
	if !moduleFileIsNewer(info) {
		return nil
	}
	if !l.files.mayDeclare(info.Path, info.Name) {
		return l.loadDeclared(info.Name)
	}
	return l.reloadModule(info)
}

// storedModule finds the stored record that moduleName stands for: the module
// that declares the name, else the one that came from a file of that name. The
// file name does not count when a file declares moduleName, because then the
// name means a module that is not stored yet. l.loadMu is held.
func (l *Loader) storedModule(moduleName string) *mib.ModuleInfo {
	if info, err := l.storage.GetModule(moduleName); err == nil {
		return info
	}

	modules, err := l.storage.ListModules()
	if err != nil {
		return nil
	}
	for _, info := range modules {
		base := filepath.Base(info.Path)
		if info.Path == "" || strings.TrimSuffix(base, filepath.Ext(base)) != moduleName {
			continue
		}
		if len(l.files.declaring(moduleName)) > 0 {
			return nil
		}
		return info
	}
	return nil
}

// storedPath returns the file the stored module that declares moduleName came from, or "".
func (l *Loader) storedPath(moduleName string) string {
	if info, err := l.storage.GetModule(moduleName); err == nil {
		return info.Path
	}
	return ""
}

// moduleFileIsNewer reports whether a module's file was written since it was parsed; unknown path or stat failure counts as not newer.
func moduleFileIsNewer(info *mib.ModuleInfo) bool {
	if info.Path == "" {
		return false
	}

	fi, err := os.Stat(info.Path)
	if err != nil {
		return false
	}

	return fi.ModTime().After(info.LoadedAt)
}

// LoadModule parses a MIB module and replaces whatever the store holds for it.
func (l *Loader) LoadModule(moduleName string) error {
	l.loadMu.Lock()
	defer l.loadMu.Unlock()

	return l.loadModule(moduleName)
}

// parsedModule is one module as the parser describes it, held in memory before
// anything in the store is touched.
type parsedModule struct {
	info   *mib.ModuleInfo
	oids   []*mib.OIDMetadata
	tables []*mib.TableInfo
}

// loadModule is LoadModule with l.loadMu held.
func (l *Loader) loadModule(moduleName string) error {
	info, err := l.readModule(moduleName)
	if err != nil {
		return &ModuleLoadError{Module: moduleName, Op: "read", Err: err}
	}
	return l.storeModule(info)
}

// loadDeclared is loadModule for a name that only the declaring module answers to.
func (l *Loader) loadDeclared(moduleName string) error {
	// Checked before gosmi is asked, so that asking again does not parse again.
	if other, declared := l.files.misnamed(moduleName); other != "" && len(l.files.declaring(moduleName)) == 0 {
		return &ModuleLoadError{Module: moduleName, Op: "read",
			Err: &ModuleSourceError{Module: declared, Path: other}}
	}

	info, err := l.readModule(moduleName)
	if err == nil && info.Name != moduleName {
		err = &ModuleSourceError{Module: info.Name, Path: info.Path}
	}
	if err != nil {
		return &ModuleLoadError{Module: moduleName, Op: "read", Err: err}
	}
	return l.storeModule(info)
}

// reloadModule parses a stored module again from the file it came from, and
// from no other: if gosmi cannot open that file, the stored copy stays.
func (l *Loader) reloadModule(stored *mib.ModuleInfo) error {
	file := filepath.Base(stored.Path)
	request := file
	// By its name, a module gosmi already read as an import is not read twice.
	if stem, _, _ := strings.Cut(file, "."); stem == stored.Name {
		request = stored.Name
	}
	isStored := func(info *mib.ModuleInfo) bool {
		return info.Name == stored.Name && info.Path == stored.Path
	}

	info, err := l.parser.LoadModule(request)
	if (err == nil && !isStored(info)) || (err != nil && request != file) {
		// Another file of this module came first, by its name or as an import.
		// gosmi keeps the first one, so start over with the right file.
		l.parser.Reload()
		info, err = l.parser.LoadModule(file)
	}
	if err == nil && !isStored(info) {
		err = &ModuleSourceError{Module: info.Name, Path: info.Path}
	}
	if err != nil {
		return &ModuleLoadError{Module: stored.Name, Op: "read " + stored.Path + " for", Err: err}
	}
	return l.storeModule(info)
}

// storeModule parses the objects of a module gosmi has read and replaces the
// stored copy. It parses before deleting, so a failed parse leaves the store
// unchanged. l.loadMu is held.
func (l *Loader) storeModule(info *mib.ModuleInfo) error {
	parsed, err := l.parseModule(info)
	if err != nil {
		return err
	}

	err = l.replaceModule(parsed)

	// Bumped only after the store write ends, so a consumer that reads the
	// revision and then sweeps the store is guaranteed to see everything that
	// revision accounts for. A write that failed part way changed the store too.
	l.revision.Add(1)

	if err != nil {
		return err
	}

	slog.Info("Loaded MIB module",
		"module", info.Name, "oids", len(parsed.oids), "tables", len(parsed.tables))

	return nil
}

// readModule has gosmi read the file of moduleName: the one that declares it,
// else the one of that name. A module gosmi already holds is used as it is,
// because an import loads the uploaded file first. l.loadMu is held.
func (l *Loader) readModule(moduleName string) (*mib.ModuleInfo, error) {
	if !slices.Contains(l.parser.MissingDependencies(moduleName), moduleName) {
		return l.parser.LoadModule(moduleName)
	}

	misnamed, _ := l.files.misnamed(moduleName)
	if misnamed == "" {
		info, err := l.parser.LoadModule(moduleName)
		if err == nil {
			return info, nil
		}
		if file := l.files.find(moduleName, l.storedPath(moduleName)); file != "" {
			return l.parser.LoadModule(file)
		}
		return nil, err
	}

	if file := l.files.find(moduleName, l.storedPath(moduleName)); file != "" {
		return l.parser.LoadModule(file)
	}
	return l.parser.LoadModule(moduleName)
}

// parseModule parses the objects and tables of a module gosmi has read, without
// touching the store. l.loadMu is held.
func (l *Loader) parseModule(info *mib.ModuleInfo) (*parsedModule, error) {
	moduleName := info.Name

	oids, report, err := l.parser.ParseModuleWithReport(moduleName)
	if err != nil {
		return nil, &ModuleLoadError{Module: moduleName, Op: "parse", Err: err}
	}

	// The parser can start gosmi over and read the module again. Nothing is
	// stored if that gave the module of another file.
	source, err := l.parser.LoadModule(moduleName)
	if err == nil && source.Path != info.Path {
		err = &ModuleSourceError{Module: source.Name, Path: source.Path}
	}
	if err != nil {
		return nil, &ModuleLoadError{Module: moduleName, Op: "parse", Err: err}
	}

	// Unresolved IMPORTS leave some objects untyped; the module still loads.
	if degraded := report.Err(); degraded != nil {
		slog.Warn("MIB module loaded with unresolved imports", "module", moduleName, "error", degraded)
	}

	// Table metadata is an enrichment: a module with no tables is perfectly
	// normal, and losing the table descriptions of one that has them still
	// leaves every object usable. So this failure is reported and not fatal.
	tables, err := l.parser.GetTableInfo(moduleName)
	if err != nil {
		slog.Warn("Failed to read MIB table metadata", "module", moduleName, "error", err)
		tables = nil
	}

	return &parsedModule{info: info, oids: oids, tables: tables}, nil
}

// replaceModule writes a parsed module over whatever the store holds for it.
//
// The module record is what marks a module as loaded, so it is written last and
// only when every object was stored. If one was not, the others stay usable and
// the error makes the next load parse the module again.
func (l *Loader) replaceModule(parsed *parsedModule) error {
	moduleName := parsed.info.Name

	if err := l.clearModule(moduleName); err != nil {
		return err
	}

	l.partial[moduleName] = true

	var storeErr error
	storedOIDs := 0
	for _, oid := range parsed.oids {
		if err := l.storeOID(oid); err != nil {
			slog.Warn("Failed to store OID", "oid", oid.OID, "module", moduleName, "error", err)
			if storeErr == nil {
				storeErr = err
			}
			continue
		}
		storedOIDs++
	}
	if storedOIDs < len(parsed.oids) {
		slog.Warn("Stored only part of a MIB module",
			"module", moduleName, "stored", storedOIDs, "oids", len(parsed.oids))
	}

	for _, table := range parsed.tables {
		if err := l.storage.StoreTable(table); err != nil {
			slog.Warn("Failed to store MIB table", "table", table.Name, "module", moduleName, "error", err)
		}
	}

	if storeErr != nil {
		return &ModuleLoadError{Module: moduleName, Op: "store every object of", Err: storeErr}
	}
	if err := l.storage.StoreModule(parsed.info); err != nil {
		return &ModuleLoadError{Module: moduleName, Op: "store", Err: err}
	}
	delete(l.partial, moduleName)

	return nil
}

// clearModule removes a module's objects and metadata, leaving the store as if
// the module had never been loaded.
func (l *Loader) clearModule(moduleName string) error {
	if !l.partial[moduleName] && !l.HasModule(moduleName) {
		return nil
	}

	// Read only this module's objects. Scanning the whole store per module made
	// each reload cost the size of everything imported so far, which is what
	// pushed large imports past the request timeout.
	moduleOIDs, err := l.storage.ListModuleOIDs(moduleName)
	if err != nil {
		return &ModuleLoadError{Module: moduleName, Op: "list stored OIDs of", Err: err}
	}

	staleOIDs := 0
	for _, oid := range moduleOIDs {
		// By record rather than by OID: an object with no numeric identifier is
		// stored under module and name, and deleting it by its empty OID
		// removes nothing at all.
		if err := l.storage.DeleteObject(oid); err != nil {
			staleOIDs++
		}
	}
	if staleOIDs > 0 {
		slog.Warn("Failed to delete some OIDs of a MIB module; the reload may leave stale entries",
			"module", moduleName, "failed", staleOIDs, "oids", len(moduleOIDs))
	}

	if err := l.storage.DeleteModule(moduleName); err != nil {
		slog.Warn("Failed to delete MIB module metadata", "module", moduleName, "error", err)
	}

	return nil
}

// GetStorage returns the MIB metadata store.
func (l *Loader) GetStorage() *storage.Storage {
	return l.storage
}

// GetParser returns the parser, which has every configured MIB path on its search list.
func (l *Loader) GetParser() *parser.Parser {
	return l.parser
}

// GetProfileManager returns the profile manager
func (l *Loader) GetProfileManager() *profiles.Manager {
	return l.profileManager
}

// Close closes the loader and all resources
func (l *Loader) Close() error {
	var errs []error

	if l.parser != nil {
		l.parser.Close()
	}

	if l.storage != nil {
		if err := l.storage.Close(); err != nil {
			errs = append(errs, &StoreError{Op: "close MIB store", Err: err})
		}
	}

	if len(errs) > 0 {
		return &CloseError{Errs: errs}
	}

	return nil
}

// ListLoadedModules returns all loaded modules
func (l *Loader) ListLoadedModules() ([]string, error) {
	modules, err := l.storage.ListModules()
	if err != nil {
		return nil, &StoreError{Op: "list stored modules", Err: err}
	}

	names := make([]string, len(modules))
	for i, mod := range modules {
		names[i] = mod.Name
	}

	return names, nil
}
