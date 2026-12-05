package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hexOf returns 64 lowercase hex characters made of c.
func hexOf(c string) string { return strings.Repeat(c, 64) }

// bootstrapBody returns a bootstrap with version v and the given checksum
// lines (all four platforms with distinct sums when lines is nil).
func bootstrapBody(v string, lines ...string) string {
	if lines == nil {
		lines = []string{
			"SHA256_linux_amd64=" + hexOf("1"),
			"SHA256_linux_arm64=" + hexOf("2"),
			"SHA256_darwin_amd64=" + hexOf("3"),
			"SHA256_darwin_arm64=" + hexOf("4"),
		}
	}
	return "#!/usr/bin/env bash\n# dev-proxy launcher bootstrap\nVERSION=\"" + v + "\"\n" +
		strings.Join(lines, "\n") + "\n\nset -e\nmain() { :; }\n"
}

func TestParseBootstrap(t *testing.T) {
	for _, v := range []string{"1.4.0", "1.4.0-dev.1", "10.20.30", "1.4.0-dev.12"} {
		body := bootstrapBody(v)
		b, err := ParseBootstrap([]byte(body))
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if b.Version != v {
			t.Errorf("version %q, want %q", b.Version, v)
		}
		want := map[string]string{
			"linux_amd64": hexOf("1"), "linux_arm64": hexOf("2"),
			"darwin_amd64": hexOf("3"), "darwin_arm64": hexOf("4"),
		}
		if len(b.Checksums) != len(want) {
			t.Errorf("checksums %v", b.Checksums)
		}
		for k, s := range want {
			if b.Checksums[k] != s {
				t.Errorf("%s: %q, want %q", k, b.Checksums[k], s)
			}
		}
		if string(b.Raw) != body {
			t.Error("Raw is not the body")
		}
	}

	// The version line is parsed like bash: the first line with VERSION=,
	// the second "=" field, quotes removed. Quoted sums are accepted too.
	body := "#!/bin/bash\nVERSION=1.5.0\n" +
		"SHA256_linux_amd64=\"" + hexOf("a") + "\"\n" +
		"SHA256_linux_arm64=" + hexOf("b") + "\n" +
		"SHA256_darwin_amd64=" + hexOf("c") + "\n" +
		"SHA256_darwin_arm64=" + hexOf("d") + "\n"
	b, err := ParseBootstrap([]byte(body))
	if err != nil || b.Version != "1.5.0" || b.Checksums["linux_amd64"] != hexOf("a") {
		t.Errorf("unquoted version, quoted sum: %+v %v", b, err)
	}

	good := []string{
		"SHA256_linux_amd64=" + hexOf("1"),
		"SHA256_linux_arm64=" + hexOf("2"),
		"SHA256_darwin_amd64=" + hexOf("3"),
		"SHA256_darwin_arm64=" + hexOf("4"),
	}
	with := func(i int, line string) []string {
		l := append([]string(nil), good...)
		l[i] = line
		return l
	}
	bad := map[string]string{
		"version latest":          bootstrapBody("latest"),
		"version X.Y":             bootstrapBody("1.4"),
		"version rc":              bootstrapBody("1.4.0-rc.1"),
		"version dev without N":   bootstrapBody("1.4.0-dev"),
		"version empty":           bootstrapBody(""),
		"no checksum lines":       bootstrapBody("1.4.0", "echo hi"),
		"three checksum lines":    bootstrapBody("1.4.0", good[:3]...),
		"wrong order":             bootstrapBody("1.4.0", good[1], good[0], good[2], good[3]),
		"uppercase hex":           bootstrapBody("1.4.0", with(0, "SHA256_linux_amd64="+hexOf("A"))...),
		"63 characters":           bootstrapBody("1.4.0", with(1, "SHA256_linux_arm64="+hexOf("1")[:63])...),
		"65 characters":           bootstrapBody("1.4.0", with(2, "SHA256_darwin_amd64="+hexOf("1")+"1")...),
		"not hex":                 bootstrapBody("1.4.0", with(3, "SHA256_darwin_arm64="+hexOf("g"))...),
		"empty sum":               bootstrapBody("1.4.0", with(3, "SHA256_darwin_arm64=")...),
		"blank line before sums":  bootstrapBody("1.4.0", append([]string{""}, good...)...),
		"no VERSION line":         strings.Join(good, "\n") + "\n",
		"empty body":              "",
		"sum with trailing space": bootstrapBody("1.4.0", with(0, "SHA256_linux_amd64="+hexOf("1")+" ")...),
	}
	for name, body := range bad {
		if b, err := ParseBootstrap([]byte(body)); err == nil {
			t.Errorf("%s: accepted: %+v", name, b)
		}
	}
}

func TestParseBootstrapRejectsHTML(t *testing.T) {
	for _, body := range []string{
		"<!DOCTYPE html>\n<html><head><title>Sign in</title></head><body>Wi-Fi login</body></html>\n",
		// A page that shows the file still is not the file.
		"<html><body><pre>\nVERSION=\"1.4.0\"\n</pre>\n<pre>SHA256_linux_amd64=" + hexOf("1") + "</pre></body></html>\n",
	} {
		if b, err := ParseBootstrap([]byte(body)); err == nil {
			t.Errorf("accepted %q: %+v", body, b)
		}
	}
}

// The old bash launcher (a valid script with a plain version) is not a
// bootstrap: it has no checksum lines.
func TestParseBootstrapRejectsOldBashScript(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "scripts", "start-proxy-1.3.0.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if v := ScriptVersion(string(body)); v != "1.3.0" {
		t.Fatalf("fixture version %q", v)
	}
	if b, err := ParseBootstrap(body); err == nil {
		t.Errorf("accepted the bash 1.3.0 script: %+v", b)
	}
}
