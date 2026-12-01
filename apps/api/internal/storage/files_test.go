package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileStorePutOpenReplace(t *testing.T) {
	store := NewFileStore(t.TempDir())
	res, err := store.Put("perflab", "w1.zip", strings.NewReader("first"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Size != 5 || res.SHA256 != "a7937b64b8caa58f03721bb6bacf5c78cb235febe0e70b1b84cd99541461a08e" {
		t.Fatalf("put result = %+v", res)
	}
	if _, err := store.Put("perflab", "w1.zip", strings.NewReader("second"), 100); err != nil {
		t.Fatal(err)
	}
	f, info, err := store.Open("perflab", "w1.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, _ := io.ReadAll(f)
	if string(got) != "second" || info.Size() != 6 {
		t.Fatalf("content = %q (size %d), want the replacement", got, info.Size())
	}
}

func TestFileStoreRejectsOversizeAndLeavesNoTemporaryFile(t *testing.T) {
	root := t.TempDir()
	store := NewFileStore(root)
	_, err := store.Put("perflab", "big.zip", strings.NewReader("0123456789"), 9)
	if !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("err = %v, want ErrFileTooLarge", err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "perflab"))
	if len(entries) != 0 {
		t.Fatalf("left files behind: %v", entries)
	}
}

func TestFileStoreRejectsPathTricks(t *testing.T) {
	store := NewFileStore(t.TempDir())
	for _, c := range [][2]string{{"..", "x"}, {"perflab", ".."}, {"a/b", "x"}, {"perflab", `a\b`}, {"", "x"}, {"perflab", "."}} {
		if _, err := store.Put(c[0], c[1], strings.NewReader("x"), 10); !errors.Is(err, ErrBadPath) {
			t.Errorf("Put(%q, %q) err = %v, want ErrBadPath", c[0], c[1], err)
		}
		if _, _, err := store.Open(c[0], c[1]); !errors.Is(err, ErrBadPath) {
			t.Errorf("Open(%q, %q) err = %v, want ErrBadPath", c[0], c[1], err)
		}
	}
}

func TestFileStoreMissing(t *testing.T) {
	root := t.TempDir()
	store := NewFileStore(root)
	if _, err := store.Put("perflab", "a.zip", strings.NewReader("x"), 10); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "perflab", "dir.zip"), 0o755); err != nil {
		t.Fatal(err)
	}
	missing, err := store.Missing("perflab", []string{"a.zip", "b.zip", "dir.zip"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(missing, ",") != "b.zip,dir.zip" {
		t.Fatalf("missing = %v", missing)
	}
	if _, _, err := store.Open("perflab", "dir.zip"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("opening a directory: err = %v, want ErrNotExist", err)
	}
}
