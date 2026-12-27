package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gorilla/mux"

	"github.com/jeremyhahn/go-netmon/internal/mib/parser"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

const maxUploadSize = 10 << 20 // 10 MB

// MIBImportRequestError reports an import request the server refused before
// reading the upload.
type MIBImportRequestError struct {
	Field string
	Value string
}

func (e *MIBImportRequestError) Error() string {
	return "mib import: invalid " + e.Field + " " + strconv.Quote(e.Value) +
		": want true or false"
}

// MIBUploadError reports an uploaded MIB file that could not be written to, or
// read back from, the server's MIB directory.
type MIBUploadError struct {
	Op   string
	Path string
	Err  error
}

func (e *MIBUploadError) Error() string {
	return "mib import: " + e.Op + " " + strconv.Quote(e.Path) + ": " + e.Err.Error()
}

func (e *MIBUploadError) Unwrap() error { return e.Err }

// MIBRefreshError reports a module whose objects could not be reloaded into the
// poller's metadata store.
type MIBRefreshError struct {
	Module string
	Err    error
}

func (e *MIBRefreshError) Error() string {
	return "mib import: reload objects for module " + strconv.Quote(e.Module) +
		": " + e.Err.Error()
}

func (e *MIBRefreshError) Unwrap() error { return e.Err }

// MIBModuleMismatchError reports a stored MIB file that no longer declares the
// module it was stored for.
type MIBModuleMismatchError struct {
	Module   string
	Declared string
}

func (e *MIBModuleMismatchError) Error() string {
	return "the stored file declares module " + strconv.Quote(e.Declared) +
		", want " + strconv.Quote(e.Module)
}

// MIBUploadSourceError reports an import whose module the parser took from a
// file other than the uploaded one.
type MIBUploadSourceError struct {
	Module string
}

func (e *MIBUploadSourceError) Error() string {
	return "module " + strconv.Quote(e.Module) + " was not read from the uploaded file"
}

// MIBDependencyError reports modules a stored one was read with and that cannot
// be loaded again.
type MIBDependencyError struct {
	Missing []string
}

func (e *MIBDependencyError) Error() string {
	return "cannot load the modules it needs: " + strings.Join(e.Missing, ", ")
}

// MIBUndoError reports an import that failed with Err after it may have replaced
// the objects of a stored module, and whose undo could not reload them. The
// message leaves Undo out, which can name a server path: it is logged.
type MIBUndoError struct {
	Err  error
	Undo error
}

const undoFailedMessage = "the objects of the stored module could not be reloaded from its file"

func (e *MIBUndoError) Error() string { return e.Err.Error() + "; " + undoFailedMessage }

func (e *MIBUndoError) Unwrap() error { return e.Err }

// importLock lets one MIB import run at a time. The zero value is ready to use.
type importLock struct {
	once sync.Once
	held chan struct{}
}

// lock waits for the import ahead of this one, or for ctx to end.
func (l *importLock) lock(ctx context.Context) error {
	l.once.Do(func() { l.held = make(chan struct{}, 1) })
	select {
	case l.held <- struct{}{}:
		return nil
	default:
	}

	select {
	case l.held <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// unlock lets the next import run. Only the holder may call it.
func (l *importLock) unlock() { <-l.held }

// MIBParseError reports a MIB source file the parser could not turn into a
// module.
//
// Stage separates the two failures that look alike and mean different things:
// "file" is an upload that is not a MIB this parser can read, which is the
// caller's input, while "module" is the parser failing to finish a file it had
// already accepted, which is the server's problem.
type MIBParseError struct {
	Stage string
	Name  string
	Err   error
}

func (e *MIBParseError) Error() string {
	if e.Stage == "file" {
		return "failed to parse MIB file: " + e.Err.Error()
	}
	return "failed to parse module: " + e.Err.Error()
}

func (e *MIBParseError) Unwrap() error { return e.Err }

// MIBLoaderError reports that this server has no usable MIB parser, so it
// cannot accept a module however well formed the upload is.
type MIBLoaderError struct {
	Reason string
}

func (e *MIBLoaderError) Error() string { return e.Reason }

// mibUpload is an uploaded MIB file written to the MIB directory, with the content it displaced for rollback.
type mibUpload struct {
	// root is the uploaded-MIB directory, held open. Every operation below
	// names a file relative to it and is resolved by the kernel against that
	// open directory, so a name that would leave it cannot be followed.
	root *os.Root
	// name is the file's name within root, never a path.
	name     string
	path     string
	previous []byte
	existed  bool
}

// close releases the directory handle. It is separate from restore because a
// successful upload also has to release it.
func (u *mibUpload) close() {
	if u.root != nil {
		// A directory handle; closing it cannot affect what was written
		// through it.
		_ = u.root.Close()
	}
}

// restore puts back whatever the upload displaced, removing the uploaded file
// when it displaced nothing.
func (u *mibUpload) restore() error {
	if !u.existed {
		if err := u.root.Remove(u.name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return &MIBUploadError{Op: "remove", Path: u.path, Err: err}
		}
		return nil
	}
	if err := u.root.WriteFile(u.name, u.previous, 0o644); err != nil {
		return &MIBUploadError{Op: "restore", Path: u.path, Err: err}
	}
	return nil
}

// importedMIB is what the server did with an uploaded module.
type importedMIB struct {
	record   *storage.MIB
	replaced bool

	// unresolved counts the module's objects discarded for having no OID.
	unresolved int

	// missingImports names unfound imported modules; untyped names objects left without a type.
	missingImports []string
	untyped        []string
}

// handleImportMIB imports an uploaded MIB; ?replace=true refreshes an existing module in place, otherwise an existing one is a 409.
func (s *Server) handleImportMIB(w http.ResponseWriter, r *http.Request) {
	// Limit upload size
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)

	// Parse multipart form
	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		http.Error(w, "file too large or invalid form", http.StatusBadRequest)
		return
	}

	replace, err := replaceRequested(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	tags := parseTagList(r.FormValue("tags"))

	// Get the uploaded file
	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "failed to read file: "+err.Error(), http.StatusBadRequest)
		return
	}
	// The uploaded part is read-only; closing it cannot affect the copy below.
	defer func() { _ = file.Close() }()

	name := filepath.Base(header.Filename)
	if name == "." || name == string(filepath.Separator) {
		http.Error(w, "upload has no usable file name", http.StatusBadRequest)
		return
	}

	outcome, err := s.importMIBSource(r.Context(), name, file, tags, replace)
	if err != nil {
		log.Printf("Failed to import MIB %s: %v", name, err)
		writeImportError(w, err)
		return
	}

	verb := "imported"
	status := http.StatusCreated
	if outcome.replaced {
		verb = "updated"
		status = http.StatusOK
	}

	log.Printf("Successfully %s MIB: %s (%d objects)", verb, outcome.record.Name, outcome.record.ObjectCount)

	respondJSON(w, status, map[string]interface{}{
		"mib":                outcome.record,
		"replaced":           outcome.replaced,
		"unresolved":         outcome.unresolved,
		"unresolved_imports": nonNilStrings(outcome.missingImports),
		"untyped":            nonNilStrings(outcome.untyped),
		"message": fmt.Sprintf("Successfully %s MIB %s with %d objects",
			verb, outcome.record.Name, outcome.record.ObjectCount),
	})
}

// replaceRequested reports whether the caller asked to refresh a module that is
// already imported. It is opt-in, so an upload can never silently overwrite a
// module someone else imported.
func replaceRequested(r *http.Request) (bool, error) {
	raw := r.URL.Query().Get("replace")
	if raw == "" {
		raw = r.FormValue("replace")
	}
	if raw == "" {
		return false, nil
	}

	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, &MIBImportRequestError{Field: "replace", Value: raw}
	}
	return value, nil
}

// parseTagList splits the comma-separated tags field of an upload.
func parseTagList(field string) []string {
	if field == "" {
		return nil
	}
	var tags []string
	for _, tag := range strings.Split(field, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

// moduleParser returns the loader's parser, which has every configured MIB path
// on its search list so vendor modules can resolve their imports.
func (s *Server) moduleParser() (*parser.Parser, error) {
	if s.mibLoader == nil {
		return nil, &MIBLoaderError{Reason: "MIB loader not available"}
	}

	loaderParser := s.mibLoader.GetParser()
	if loaderParser == nil {
		return nil, &MIBLoaderError{Reason: "MIB parser not available"}
	}
	return loaderParser, nil
}

// importMIBSource stores one MIB source and records its module, rolling back a file that does not parse; shared by upload and config import.
//
// It holds s.mibImports from the snapshot of the stored file to the end of the
// undo, so an undo never touches what another import stored. That lock is taken
// first: the loader, parser and record store take their own locks under it and
// never call back into an import. Callers pass content they already received in
// full, so a slow client does not hold it.
func (s *Server) importMIBSource(
	ctx context.Context,
	fileName string,
	content io.Reader,
	tags []string,
	replace bool,
) (*importedMIB, error) {
	loaderParser, err := s.moduleParser()
	if err != nil {
		return nil, err
	}

	if lockErr := s.mibImports.lock(ctx); lockErr != nil {
		return nil, lockErr
	}
	defer s.mibImports.unlock()

	upload, err := s.saveUploadedMIB(fileName, content)
	if err != nil {
		return nil, err
	}
	// The directory handle is only needed while the upload can still be undone;
	// every path below is past that point once this returns.
	defer upload.close()

	moduleInfo, err := loaderParser.LoadUploadedFile(upload.path, s.storedModuleSource())
	if err != nil {
		undoUpload(upload, "parse")
		return nil, &MIBParseError{Stage: "file", Name: fileName, Err: err}
	}

	oids, report, err := loaderParser.ParseModuleWithReport(moduleInfo.Name)
	if err != nil {
		undoParse(upload, loaderParser)
		return nil, &MIBParseError{Stage: "module", Name: moduleInfo.Name, Err: err}
	}
	if err = checkUploadedModule(loaderParser, moduleInfo.Name, upload.path); err != nil {
		undoParse(upload, loaderParser)
		return nil, &MIBParseError{Stage: "module", Name: moduleInfo.Name, Err: err}
	}
	if replace {
		if err = s.checkDependencies(loaderParser, moduleInfo.Name, moduleInfo.Imports, report); err != nil {
			undoParse(upload, loaderParser)
			return nil, &MIBRefreshError{Module: moduleInfo.Name, Err: err}
		}
	}
	if unresolved := report.UnresolvedCount(); unresolved > 0 {
		log.Printf("MIB %s: %d of %d objects resolved to no OID and were discarded",
			moduleInfo.Name, unresolved, unresolved+len(oids))
	}
	if degraded := report.Err(); degraded != nil {
		log.Printf("Warning: %v", degraded)
	}

	stored, previous, err := s.storeParsedMIB(ctx, moduleInfo.Name, storage.MIBContent{
		FilePath:    upload.path,
		Description: moduleInfo.Description,
		ObjectCount: len(oids),
	}, tags, replace)
	if err != nil {
		if undoErr := s.undoStore(upload, loaderParser, previous); undoErr != nil {
			return nil, &MIBUndoError{Err: err, Undo: undoErr}
		}
		return nil, err
	}
	stored.unresolved = report.UnresolvedCount()
	stored.missingImports = report.MissingImports
	stored.untyped = report.Untyped
	return stored, nil
}

// nonNilStrings keeps an empty list an empty JSON array rather than null, so
// a client can read the field without a null check.
func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// saveUploadedMIB writes an upload into the server's MIB directory, keeping the
// bytes it displaced so the write can be undone.
func (s *Server) saveUploadedMIB(name string, content io.Reader) (*mibUpload, error) {
	mibDir := s.uploadedMIBDir()

	// Names are resolved against the open MIB store directory, so the kernel refuses symlinked or escaping names.
	// #nosec G703 -- mibStoragePath is this server's configured storage directory, not request input.
	store, err := os.OpenRoot(s.mibStoragePath)
	if err != nil {
		return nil, &MIBUploadError{Op: "open storage", Path: s.mibStoragePath, Err: err}
	}
	// The store handle exists only to reach the uploaded/ directory below.
	defer func() { _ = store.Close() }()

	if mkdirErr := store.MkdirAll("uploaded", 0o755); mkdirErr != nil {
		return nil, &MIBUploadError{Op: "create directory", Path: mibDir, Err: mkdirErr}
	}

	root, err := store.OpenRoot("uploaded")
	if err != nil {
		return nil, &MIBUploadError{Op: "open directory", Path: mibDir, Err: err}
	}

	path := filepath.Join(mibDir, name)
	upload := &mibUpload{root: root, name: name, path: path}

	previous, err := root.ReadFile(name)
	switch {
	case err == nil:
		upload.previous, upload.existed = previous, true
	case !errors.Is(err, os.ErrNotExist):
		upload.close()
		return nil, &MIBUploadError{Op: "read existing", Path: path, Err: err}
	}

	dst, err := root.Create(name)
	if err != nil {
		upload.close()
		return nil, &MIBUploadError{Op: "create", Path: path, Err: err}
	}

	if _, err := io.Copy(dst, content); err != nil {
		// The handle is about to be abandoned; the copy error is the one that
		// matters and restore rewrites the file anyway.
		_ = dst.Close()
		undoUpload(upload, "write")
		return nil, &MIBUploadError{Op: "write", Path: path, Err: err}
	}
	// Closed explicitly so a flush failure is caught before the file is parsed.
	if err := dst.Close(); err != nil {
		undoUpload(upload, "write")
		return nil, &MIBUploadError{Op: "write", Path: path, Err: err}
	}

	return upload, nil
}

// undoUpload rolls back an upload, logging a rollback that itself fails.
func undoUpload(upload *mibUpload, stage string) {
	if err := upload.restore(); err != nil {
		log.Printf("WARNING: %s failed and the previous MIB file could not be restored: %v",
			stage, err)
	}
}

// undoParse rolls back an upload whose module the parser already holds, and
// makes the parser drop it.
func undoParse(upload *mibUpload, loaderParser *parser.Parser) {
	undoUpload(upload, "parse")
	loaderParser.Reload()
}

// checkUploadedModule checks that a load by module name, which is how the loader
// stores the objects, uses the module of the uploaded file at path.
func checkUploadedModule(loaderParser *parser.Parser, module, path string) error {
	info, err := loaderParser.LoadModule(module)
	if err != nil {
		return err
	}
	if info.Name != module || info.Path != filepath.Clean(path) {
		return &MIBUploadSourceError{Module: module}
	}
	return nil
}

// checkDependencies refuses a refresh that would take the OID or the type from a
// stored object because a module it was read with cannot be loaded any more. An
// import that is new in this version is only reported, as for a first import.
func (s *Server) checkDependencies(
	loaderParser *parser.Parser,
	module string,
	imports []string,
	report *parser.ParseReport,
) error {
	if len(report.Unresolved) == 0 && len(report.Untyped) == 0 {
		return nil
	}
	objects := s.mibLoader.GetStorage()
	stored, err := objects.GetModule(module)
	if err != nil {
		return nil //nolint:nilerr // Without a stored module there are no objects to lose.
	}
	missing := loaderParser.MissingDependencies(slices.DeleteFunc(slices.Clone(imports),
		func(name string) bool { return !slices.Contains(stored.Imports, name) })...)
	if len(missing) == 0 {
		return nil
	}

	previous, err := objects.ListModuleOIDs(module)
	if err != nil {
		return err
	}
	for _, object := range previous {
		if object.OID != "" && slices.Contains(report.Unresolved, object.Name) ||
			object.Type != "" && slices.Contains(report.Untyped, object.Name) {
			return &MIBDependencyError{Missing: missing}
		}
	}
	return nil
}

// undoStore rolls back an upload that parsed but could not be stored. A non-nil
// previous is the stored module whose objects the failed store may have
// replaced; an error means they could not be reloaded.
func (s *Server) undoStore(upload *mibUpload, loaderParser *parser.Parser, previous *storage.MIB) error {
	undoUpload(upload, "store")

	if previous == nil {
		// The parser still holds the refused bytes and would keep serving them.
		loaderParser.Reload()
		return nil
	}
	if err := s.reloadStoredObjects(loaderParser, previous); err != nil {
		log.Printf("WARNING: store failed and the previous MIB objects could not be reloaded: %v", err)
		return err
	}
	return nil
}

// reloadStoredObjects replaces a stored module's objects with those of its own
// source file. It replaces nothing when that file is missing or declares another
// module.
func (s *Server) reloadStoredObjects(loaderParser *parser.Parser, stored *storage.MIB) error {
	info, err := loaderParser.LoadExactFile(s.storedModuleFile(stored), s.storedModuleSource())
	if err != nil {
		return &MIBRefreshError{Module: stored.Name, Err: err}
	}
	if info.Name != stored.Name {
		// Do not go on serving the other module from this file.
		loaderParser.Reload()
		return &MIBRefreshError{
			Module: stored.Name,
			Err:    &MIBModuleMismatchError{Module: stored.Name, Declared: info.Name},
		}
	}

	// The parser holds the module of that file now, so this load by name uses it.
	return s.refreshModuleObjects(stored.Name)
}

// storedModuleFile is the full path of a stored module's source file. The record
// names the file; the directory is the current upload directory, which may have
// moved since the import.
func (s *Server) storedModuleFile(m *storage.MIB) string {
	if m.FilePath == "" {
		return filepath.Join(s.uploadedMIBDir(), m.Name)
	}
	return filepath.Join(s.uploadedMIBDir(), filepath.Base(m.FilePath))
}

// storedModuleSource finds the file a module was stored from, for a module that
// is not in a file of its own name: the record of its import names it, or else
// the module in the loader's store.
func (s *Server) storedModuleSource() parser.ModuleFiles {
	return func(module string) string {
		if record, err := s.storage.GetMIBByName(context.Background(), module); err == nil {
			return s.storedModuleFile(record)
		}
		if info, err := s.mibLoader.GetStorage().GetModule(module); err == nil {
			return info.Path
		}
		return ""
	}
}

// storeParsedMIB records a freshly parsed module, either as a new import or as
// an in-place refresh of the record that already holds its name. When it fails
// after touching the module's objects, the returned record is the stored module
// to reload them for.
func (s *Server) storeParsedMIB(
	ctx context.Context,
	name string,
	content storage.MIBContent,
	tags []string,
	replace bool,
) (*importedMIB, *storage.MIB, error) {
	existing, err := s.storage.GetMIBByName(ctx, name)

	var notFound *storage.MIBNotFoundError
	switch {
	case errors.As(err, &notFound):
		// Not imported yet: a refresh imports it.
		created, createErr := s.createParsedMIB(ctx, name, content, tags)
		return created, nil, createErr
	case err != nil:
		return nil, nil, err
	case !replace:
		return nil, nil, &storage.MIBExistsError{Name: existing.Name, ID: existing.ID}
	}

	// Reload the objects before the record, so RefreshedAt advances only when objects changed.
	if refreshErr := s.refreshModuleObjects(name); refreshErr != nil {
		return nil, existing, refreshErr
	}

	record, err := s.storage.ReplaceMIBContent(ctx, name, content)
	if err != nil {
		return nil, existing, err
	}
	return &importedMIB{record: record, replaced: true}, nil, nil
}

// createParsedMIB stores a module that has not been imported before.
func (s *Server) createParsedMIB(
	ctx context.Context,
	name string,
	content storage.MIBContent,
	tags []string,
) (*importedMIB, error) {
	record := &storage.MIB{
		Name:        name,
		FilePath:    content.FilePath,
		Description: content.Description,
		ObjectCount: content.ObjectCount,
		Tags:        tags,
	}
	if err := s.storage.CreateMIB(ctx, record); err != nil {
		return nil, err
	}

	// A module that is stored but not yet in the loader's object store is still
	// usable: the loader loads it at startup and on demand. Report the failure
	// rather than failing an import that has otherwise succeeded.
	if err := s.refreshModuleObjects(name); err != nil {
		log.Printf("Warning: %v", err)
	} else {
		log.Printf("Successfully loaded MIB module %s into loader storage", name)
	}

	return &importedMIB{record: record}, nil
}

// refreshModuleObjects reloads a module's objects in the loader's store, dropping objects no longer defined.
func (s *Server) refreshModuleObjects(name string) error {
	if s.mibLoader == nil {
		return &MIBStorageError{Reason: "MIB loader not available"}
	}
	if err := s.mibLoader.LoadModule(name); err != nil {
		return &MIBRefreshError{Module: name, Err: err}
	}

	// Refresh the catalog now, detached from the request.
	go s.RefreshCatalog(context.WithoutCancel(context.Background()))

	return nil
}

// writeImportError reports why an upload could not be stored; an existing module is a 409 naming the refresh route.
func writeImportError(w http.ResponseWriter, err error) {
	var exists *storage.MIBExistsError
	if errors.As(err, &exists) {
		http.Error(w, conflictMessage(exists), http.StatusConflict)
		return
	}

	var loaderErr *MIBLoaderError
	if errors.As(err, &loaderErr) {
		http.Error(w, loaderErr.Reason, http.StatusInternalServerError)
		return
	}

	var parseErr *MIBParseError
	if errors.As(err, &parseErr) {
		if parseErr.Stage == "file" {
			http.Error(w, parseErr.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, parseErr.Error(), http.StatusInternalServerError)
		return
	}

	var uploadErr *MIBUploadError
	if errors.As(err, &uploadErr) {
		http.Error(w, "failed to save file", http.StatusInternalServerError)
		return
	}

	var refresh *MIBRefreshError
	if errors.As(err, &refresh) {
		message := refresh.Error() + "; the stored module was left unchanged"
		var undo *MIBUndoError
		if errors.As(err, &undo) {
			message += ", but " + undoFailedMessage
		}
		http.Error(w, message, http.StatusInternalServerError)
		return
	}

	http.Error(w, "failed to store MIB: "+err.Error(), http.StatusInternalServerError)
}

// conflictMessage explains what to do about a module that is already imported.
func conflictMessage(e *storage.MIBExistsError) string {
	return fmt.Sprintf(
		"MIB %s is already imported as id %d. "+
			"To refresh its objects in place, keeping its id, tags and every device and "+
			"profile assignment, re-import it with POST /api/mibs/import?replace=true "+
			"(CLI: netmon mib import --update). "+
			"DELETE /api/mibs/%d first only if you mean to drop those assignments.",
		e.Name, e.ID, e.ID)
}

// handleUpdateMIBTags updates the tags for a MIB
func (s *Server) handleUpdateMIBTags(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id, err := strconv.ParseInt(vars["id"], 10, 64)
	if err != nil {
		http.Error(w, "invalid MIB ID", http.StatusBadRequest)
		return
	}

	var req struct {
		Tags []string `json:"tags"`
	}
	if decodeErr := json.NewDecoder(r.Body).Decode(&req); decodeErr != nil {
		http.Error(w, "invalid request body: "+decodeErr.Error(), http.StatusBadRequest)
		return
	}

	if updateErr := s.storage.UpdateMIBTags(r.Context(), id, req.Tags); updateErr != nil {
		http.Error(w, "failed to update MIB tags: "+updateErr.Error(), http.StatusInternalServerError)
		return
	}

	// Get updated MIB to return
	mib, err := s.storage.GetMIB(r.Context(), id)
	if err != nil {
		http.Error(w, "failed to get updated MIB", http.StatusInternalServerError)
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"mib":     mib,
		"message": "Tags updated successfully",
	})
}
