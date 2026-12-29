package packages

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The script runs with stand-ins: a dpkg that has an interrupted upgrade, and a mirror that may be broken.
func TestGet(t *testing.T) {
	for name, mirror := range map[string]string{"the mirror works": "0", "the main server is asked": "1"} {
		bin := t.TempDir()
		calls := filepath.Join(bin, "calls")
		stub := func(program, body string) {
			text := "#!/bin/sh\necho \"" + program + " $*\" >> " + calls + "\n" + body + "\n"
			if err := os.WriteFile(filepath.Join(bin, program), []byte(text), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		// It asks what to do with a changed file, and reads the end of its input.
		stub("dpkg", `case "$*" in *--force-confold*) exit 0;; *) read answer || exit 1;; esac`)
		stub("pkg", "exit "+mirror)
		stub("apt-get", "exit 0")
		c := exec.Command("/bin/sh", "-c", "set -e\n"+Script+"get git curl")
		c.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "TMPDIR=" + bin}
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatal(name, err, string(out))
		}
		log, _ := os.ReadFile(calls)
		if !strings.Contains(string(log), "git curl") || strings.Contains(string(log), "apt-get") != (mirror == "1") {
			t.Fatal(name, string(log))
		}
	}
}
