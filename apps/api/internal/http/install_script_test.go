package httpapi

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeRelease serves what install.sh downloads: the latest pointer, one
// build for this machine and its checksums. corrupt breaks the checksum.
func fakeRelease(t *testing.T, corrupt bool) *httptest.Server {
	t.Helper()
	asset := fmt.Sprintf("labkit_v9.9.9_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	binary := []byte("#!/bin/sh\necho fake labkit\n")
	if err := tw.WriteHeader(&tar.Header{Name: fmt.Sprintf("labkit-%s-%s", runtime.GOOS, runtime.GOARCH), Mode: 0o755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	tw.Write(binary)
	tw.Close()
	gz.Close()
	sum := sha256.Sum256(buf.Bytes())
	digest := hex.EncodeToString(sum[:])
	if corrupt {
		digest = strings.Repeat("0", 64)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/cli/latest", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "v9.9.9") })
	mux.HandleFunc("/api/cli/dist/v9.9.9/"+asset, func(w http.ResponseWriter, _ *http.Request) { w.Write(buf.Bytes()) })
	mux.HandleFunc("/api/cli/dist/v9.9.9/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%s  %s\n", digest, asset)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func runInstaller(t *testing.T, srv *httptest.Server, home string, env ...string) (string, error) {
	t.Helper()
	script, err := installScripts.ReadFile("install/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-s")
	cmd.Stdin = bytes.NewReader(script)
	cmd.Env = append([]string{
		"HOME=" + home,
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"LABKIT_BASE_URL=" + srv.URL,
		// A UTF-8 locale, as students' terminals have: macOS's bash 3.2 then
		// reads a CJK character right after $name as part of the name.
		"LANG=zh_CN.UTF-8",
		"LC_ALL=zh_CN.UTF-8",
	}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestInstallScriptPutsLabkitOnEachShellsPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	srv := fakeRelease(t, false)
	bashLogin := ".profile"
	if runtime.GOOS == "darwin" {
		bashLogin = ".bash_profile"
	}
	cases := []struct {
		shell string
		env   []string
		files []string // startup files, relative to HOME, that must gain the line
	}{
		{shell: "/bin/bash", files: []string{".bashrc", bashLogin}},
		{shell: "/bin/zsh", files: []string{".zshrc"}},
		{shell: "/bin/zsh", env: []string{"ZDOTDIR=@HOME@/zdot"}, files: []string{"zdot/.zshrc"}},
		{shell: "/usr/bin/fish", files: []string{".config/fish/conf.d/labkit.fish"}},
		{shell: "/bin/dash", files: []string{".profile"}},
	}
	for _, tc := range cases {
		t.Run(filepath.Base(tc.shell)+strings.Join(tc.env, ","), func(t *testing.T) {
			home := t.TempDir()
			env := []string{"SHELL=" + tc.shell}
			for _, e := range tc.env {
				env = append(env, strings.Replace(e, "@HOME@", home, 1))
			}
			for i := 0; i < 2; i++ { // the second run must change nothing
				if out, err := runInstaller(t, srv, home, env...); err != nil {
					t.Fatalf("install run %d: %v\n%s", i+1, err, out)
				}
			}
			bin := filepath.Join(home, ".labkit", "bin", "labkit")
			if info, err := os.Stat(bin); err != nil || info.Mode()&0o111 == 0 {
				t.Fatalf("labkit not installed as an executable: %v", err)
			}
			for _, rel := range tc.files {
				rc := readFile(t, filepath.Join(home, rel))
				if n := strings.Count(rc, "Added by the LabKit installer"); n != 1 {
					t.Fatalf("%s has %d installer blocks, want exactly 1:\n%s", rel, n, rc)
				}
				if !strings.Contains(rc, "$HOME/.labkit/bin") {
					t.Fatalf("%s does not add $HOME/.labkit/bin:\n%s", rel, rc)
				}
			}
			// The CLI's own config is left to labkit: a default server
			// without a key entry makes it refuse to run.
			if _, err := os.Stat(filepath.Join(home, ".config", "labkit")); err == nil {
				t.Fatal("the installer must not write labkit's config")
			}
		})
	}
}

func TestInstallScriptPathLineWorksInPOSIXShells(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	srv := fakeRelease(t, false)
	home := t.TempDir()
	if out, err := runInstaller(t, srv, home, "SHELL=/bin/sh"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	// Sourcing the profile twice must put the directory on PATH exactly once.
	cmd := exec.Command("sh", "-c", `. "$HOME/.profile"; . "$HOME/.profile"; echo "$PATH"`)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".labkit", "bin")
	if got := strings.TrimSpace(string(out)); got != dir+":/usr/bin:/bin" {
		t.Fatalf("PATH = %q, want %s prepended once", got, dir)
	}
}

func TestInstallScriptCanLeaveStartupFilesAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	srv := fakeRelease(t, false)
	home := t.TempDir()
	if out, err := runInstaller(t, srv, home, "SHELL=/bin/bash", "LABKIT_NO_MODIFY_PATH=1"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	for _, rc := range []string{".bashrc", ".profile", ".bash_profile"} {
		if _, err := os.Stat(filepath.Join(home, rc)); err == nil {
			t.Fatalf("LABKIT_NO_MODIFY_PATH=1 must leave %s alone", rc)
		}
	}
}

func TestInstallScriptRefusesBadChecksum(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	srv := fakeRelease(t, true)
	home := t.TempDir()
	out, err := runInstaller(t, srv, home, "SHELL=/bin/sh")
	if err == nil || !strings.Contains(out, "校验和不匹配") {
		t.Fatalf("err = %v, output:\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".labkit", "bin", "labkit")); err == nil {
		t.Fatal("a build with a bad checksum was installed")
	}
}
