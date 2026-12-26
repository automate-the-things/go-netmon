package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roundTripFunc answers HTTP requests without a network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestImportListsFailedDownloads(t *testing.T) {
	list := writeSupportList(t, "IF-MIB")
	dir := t.TempDir()
	t.Chdir(dir)

	savedTransport, savedArgs := http.DefaultTransport, os.Args
	savedStdin, savedStdout := os.Stdin, os.Stdout
	t.Cleanup(func() {
		http.DefaultTransport, os.Args = savedTransport, savedArgs
		os.Stdin, os.Stdout = savedStdin, savedStdout
	})

	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    r,
		}, nil
	})

	answers := filepath.Join(dir, "answers")
	if err := os.WriteFile(answers, []byte(list+"\ntest\ny\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(answers)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()

	os.Args = []string{"mib-importer", "import"}
	os.Stdin, os.Stdout = in, out
	if err := run(); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	_, failed, found := strings.Cut(string(got), "Failed downloads:")
	if !found || !strings.Contains(failed, "IF-MIB") {
		t.Errorf("the output does not name the failed download:\n%s", got)
	}
}
