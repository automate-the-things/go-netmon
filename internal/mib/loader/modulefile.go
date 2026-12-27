package loader

import (
	"bufio"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// maxModuleHeader is how far into a file its module name is looked for; only comments can come before it.
const maxModuleHeader = 1 << 20

// moduleFiles finds the file that declares a module, for a module gosmi cannot find because no file has its name.
type moduleFiles struct {
	paths []string

	// headers keeps what each file declared, by path, so that only a new or changed file is read again.
	headers map[string]moduleHeader
}

// moduleHeader is the module a file declared when it had this time and size.
type moduleHeader struct {
	modTime time.Time
	size    int64
	module  string
}

// find returns the file name to ask gosmi for to load module, or "" when declaring finds none.
//
// Of several files it returns the one at preferred, else the first in search
// order: by directory as configured, then by file name.
func (m *moduleFiles) find(module, preferred string) string {
	found := m.declaring(module)
	if len(found) == 0 {
		return ""
	}
	chosen := found[0]
	for _, path := range found {
		if path == preferred {
			chosen = path
		}
	}
	if len(found) > 1 {
		log.Printf("Warning: MIB module %s is declared by %d files (%s); using %s",
			module, len(found), strings.Join(found, ", "), chosen)
	} else {
		log.Printf("MIB module %s is declared by %s", module, chosen)
	}
	return filepath.Base(chosen)
}

// declaring lists the files that declare module, in search order.
//
// A file named after the module is its only file, even if it is broken, unless
// it declares another module.
func (m *moduleFiles) declaring(module string) []string {
	candidates, named := m.candidates(module)
	if named != "" && m.mayDeclare(named, module) {
		if header, ok := m.header(named); ok && header.module == module {
			return []string{named}
		}
		return nil
	}

	headers := make(map[string]moduleHeader, len(candidates))
	var found []string
	for _, path := range candidates {
		header, ok := m.header(path)
		if !ok {
			continue
		}
		headers[path] = header
		if header.module == module {
			found = append(found, path)
		}
	}
	m.headers = headers
	return found
}

// misnamed returns the file gosmi opens for the name module when that file
// declares another module, and the module it declares.
func (m *moduleFiles) misnamed(module string) (path, declared string) {
	_, named := m.candidates(module)
	if named == "" || m.mayDeclare(named, module) {
		return "", ""
	}
	header, _ := m.header(named)
	return named, header.module
}

// mayDeclare reports whether the file at path declares module, or cannot be told to declare another one.
func (m *moduleFiles) mayDeclare(path, module string) bool {
	header, ok := m.header(path)
	return !ok || header.module == "" || header.module == module
}

// candidates lists the files gosmi can open by file name, in search order, and the one it opens for the name module, if any.
func (m *moduleFiles) candidates(module string) (paths []string, named string) {
	// gosmi opens the first file of a name, so a later one with the same name is out of reach.
	taken := make(map[string]bool)
	for _, listed := range filepath.SplitList(strings.Join(m.paths, string(os.PathListSeparator))) {
		dir, err := searchDir(listed)
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			// gosmi reads a leading dot or tilde as a path.
			if entry.IsDir() || name[0] == '.' || name[0] == '~' {
				continue
			}
			stem, ext, _ := strings.Cut(name, ".")
			byStem := false
			switch ext {
			case "", "mib", "my", "mi2", "txt":
				byStem = true
			}
			if named == "" && byStem && stem == module {
				named = filepath.Join(dir, name)
			}
			if !taken[name] {
				paths = append(paths, filepath.Join(dir, name))
			}
			taken[name] = true
			if byStem {
				taken[stem] = true
			}
		}
	}
	return paths, named
}

// searchDir returns dir as gosmi records it in a module's path.
func searchDir(dir string) (string, error) {
	if strings.HasPrefix(dir, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, dir[1:])
	}
	return filepath.Abs(dir)
}

// header returns what the file at path declares, reading it only when it is new or has changed.
func (m *moduleFiles) header(path string) (moduleHeader, bool) {
	// Only a regular file: opening a pipe would block.
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return moduleHeader{}, false
	}
	if known, ok := m.headers[path]; ok && known.modTime.Equal(fi.ModTime()) && known.size == fi.Size() {
		return known, true
	}

	// #nosec G304 -- path is an entry of a configured MIB directory.
	file, err := os.Open(path)
	if err != nil {
		return moduleHeader{}, false
	}
	defer func() { _ = file.Close() }()

	return moduleHeader{modTime: fi.ModTime(), size: fi.Size(), module: declaredModule(file)}, true
}

// declaredModule returns the name before DEFINITIONS at the start of a MIB file, or "" when r is not one.
func declaredModule(r io.Reader) string {
	br := bufio.NewReader(io.LimitReader(r, maxModuleHeader))
	name := nextWord(br)
	if name == "" || nextWord(br) != "DEFINITIONS" {
		return ""
	}
	return name
}

// nextWord skips blanks and comments and returns the identifier that follows, or "" when something else does.
func nextWord(br *bufio.Reader) string {
	for {
		c, err := br.ReadByte()
		if err != nil {
			return ""
		}
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
		case c == '-':
			if !skipComment(br) {
				return ""
			}
		case isLetter(c):
			return string(c) + restOfWord(br)
		default:
			return ""
		}
	}
}

// skipComment reads past a comment whose first dash is already read, and reports whether text may follow it.
func skipComment(br *bufio.Reader) bool {
	c, err := br.ReadByte()
	if err != nil || c != '-' {
		return false
	}
	// As in gosmi, a comment ends only with its line.
	for c != '\n' {
		if c, err = br.ReadByte(); err != nil {
			return false
		}
	}
	return true
}

// restOfWord returns the identifier characters that come next.
func restOfWord(br *bufio.Reader) string {
	var word []byte
	for {
		c, err := br.ReadByte()
		if err != nil {
			return string(word)
		}
		if !isLetter(c) && (c < '0' || c > '9') && c != '-' && c != '_' {
			// The byte just read can always be put back.
			_ = br.UnreadByte()
			return string(word)
		}
		word = append(word, c)
	}
}

func isLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
