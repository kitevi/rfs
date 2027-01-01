package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// serve makes files the latest release of both programs, with a list of their checksums.
// It returns the names of the files that are asked for.
func serve(t *testing.T, files map[string]string) *[]string {
	t.Helper()
	list := ""
	for name, data := range files {
		list += sum([]byte(data)) + "  " + name + "\n"
	}
	asked := new([]string)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Base(r.URL.Path)
		if r.URL.Path == "/releases/latest/download/"+name { // GitHub redirects twice
			http.Redirect(w, r, "/releases/download/"+name, http.StatusFound)
			return
		}
		if r.URL.Path == "/releases/download/"+name {
			http.Redirect(w, r, "/"+name, http.StatusFound)
			return
		}
		*asked = append(*asked, name)
		switch {
		case files == nil:
			http.NotFound(w, r)
		case name == rfs.sums || name == ytdlp.sums:
			w.Write([]byte(list))
		case strings.HasPrefix(files[name], "http:"), strings.HasPrefix(files[name], "/"):
			http.Redirect(w, r, files[name], http.StatusFound)
		case files[name] == "wrong":
			w.Write([]byte("tampered"))
		default:
			w.Write([]byte(files[name]))
		}
	}))
	t.Cleanup(server.Close)
	rfs.url, ytdlp.url, client.Transport = server.URL, server.URL, server.Client().Transport
	return asked
}

func archive(t *testing.T, name, data string) string {
	t.Helper()
	var packed bytes.Buffer
	zipped := gzip.NewWriter(&packed)
	files := tar.NewWriter(zipped)
	for _, file := range [][2]string{{"README.md", "read me"}, {name, data}} {
		files.WriteHeader(&tar.Header{Name: file[0], Size: int64(len(file[1])), Mode: 0o644})
		files.Write([]byte(file[1]))
	}
	files.Close()
	zipped.Close()
	return packed.String()
}

func content(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

func TestUpdate(t *testing.T) {
	platform := "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	good := archive(t, "rfs", "new")
	for name, test := range map[string]struct {
		files map[string]string
		want  string // the program afterwards
		err   string
	}{
		"newer":           {map[string]string{"rfs_2026.1231.90000" + platform: good, "rfs_2026.1231.90000_plan9_arm.tar.gz": "x"}, "new", ""},
		"the same":        {map[string]string{"rfs_2026.709.200111" + platform: good}, "old", ""},
		"older":           {map[string]string{"rfs_2026.79.200111" + platform: good}, "old", ""},
		"for another":     {map[string]string{"rfs_2026.1231.90000_plan9_arm.tar.gz": good}, "old", "no archive"},
		"without rfs":     {map[string]string{"rfs_2026.1231.90000" + platform: archive(t, "rsf", "new")}, "old", "find rfs"},
		"tampered":        {map[string]string{"rfs_2026.1231.90000" + platform: "wrong"}, "old", "checksum"},
		"moved off HTTPS": {map[string]string{"rfs_2026.1231.90000" + platform: "http://example.com/"}, "old", "refuse"},
		"in circles":      {map[string]string{"rfs_2026.1231.90000" + platform: "/releases/latest/download/rfs_2026.1231.90000" + platform}, "old", "refuse"},
		"no release":      {nil, "old", "404"},
	} {
		serve(t, test.files)
		program := filepath.Join(t.TempDir(), "rfs")
		os.WriteFile(program, []byte("old"), 0o755)
		updated, err := Update(t.Context(), program, "2026.709.200111")
		if updated != (test.want == "new") || content(program) != test.want {
			t.Errorf("%s: updated %v to %q", name, updated, content(program))
		}
		if (err == nil) != (test.err == "") || err != nil && !strings.Contains(err.Error(), test.err) {
			t.Errorf("%s: %v, want %q", name, err, test.err)
		}
		if updated && content(program+".bak") != "old" {
			t.Errorf("%s: the old program is gone", name)
		}
		if info, _ := os.Stat(program); info.Mode() != 0o755 {
			t.Errorf("%s: mode %s", name, info.Mode())
		}
	}
}

func TestYTDLP(t *testing.T) {
	program := filepath.Join(t.TempDir(), "tools", "yt-dlp")
	for _, step := range []struct {
		latest string
		asked  int
		backup string
	}{{"first", 2, ""}, {"first", 1, ""}, {"second", 2, "first"}, {"third", 2, "second"}} {
		files := map[string]string{}
		for _, name := range []string{"yt-dlp_linux", "yt-dlp_musllinux", "yt-dlp_linux_aarch64", "yt-dlp_musllinux_aarch64"} {
			files[name] = step.latest
		}
		asked := serve(t, files)
		if err := YTDLP(t.Context(), program); err != nil || content(program) != step.latest || content(program+".bak") != step.backup {
			t.Errorf("%q, %v, backup %q, want %+v", content(program), err, content(program+".bak"), step)
		}
		if info, _ := os.Stat(program); info.Mode() != 0o755 || len(*asked) != step.asked {
			t.Errorf("%s: mode %s, asked for %v", step.latest, info.Mode(), *asked)
		}
	}
	serve(t, nil)
	if err := YTDLP(t.Context(), program); err == nil || content(program) != "third" {
		t.Errorf("no release: %q, %v", content(program), err)
	}
}
