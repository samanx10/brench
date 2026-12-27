package main

// Third-party notices for the licence page, generated from the modules that
// are compiled into the brench binary (go list -deps of the main package).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type dep struct {
	Path, Version, SPDX, URL, Text string
}

type fontLicence struct {
	File, License, Text string
}

// thirdParty lists the Go toolchain and every module required by go.mod
// (direct and indirect: with module graph pruning that is the set that
// provides brench's packages), with the text of its licence and NOTICE.
// The sources are read from the module cache; a module missing there is
// downloaded with `go mod download`.
func thirdParty() ([]dep, error) {
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		return nil, err
	}
	var mods [][2]string
	inBlock := false
	for _, l := range strings.Split(normalizeNL(string(gomod)), "\n") {
		l = strings.TrimSpace(strings.SplitN(l, "//", 2)[0])
		switch {
		case l == "require (":
			inBlock = true
			continue
		case l == ")":
			inBlock = false
			continue
		case strings.HasPrefix(l, "require "):
			l = strings.TrimPrefix(l, "require ")
		case !inBlock:
			continue
		}
		if f := strings.Fields(l); len(f) == 2 {
			mods = append(mods, [2]string{f[0], f[1]})
		}
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i][0] < mods[j][0] })

	var deps []dep
	goText, err := os.ReadFile(filepath.Join(goRoot(), "LICENSE"))
	if err != nil {
		return nil, err
	}
	deps = append(deps, dep{Path: "Go (standard library and runtime)", Version: goVersion(), SPDX: spdx(string(goText)), URL: "https://go.dev/LICENSE", Text: tidy(goText)})

	for _, m := range mods {
		dir, err := modDir(m[0], m[1])
		if err != nil {
			return nil, err
		}
		text, err := licenceText(dir)
		if err != nil {
			return nil, fmt.Errorf("%s@%s: %w", m[0], m[1], err)
		}
		deps = append(deps, dep{Path: m[0], Version: m[1], SPDX: spdx(text), URL: "https://pkg.go.dev/" + m[0] + "@" + m[1], Text: text})
		if m[0] == "golang.org/x/image" {
			readme, err := os.ReadFile(filepath.Join(dir, "font", "gofont", "ttfs", "README"))
			if err == nil {
				deps = append(deps, dep{Path: "Go fonts (golang.org/x/image/font/gofont)", Version: m[1], SPDX: "BSD-3-Clause", URL: "https://go.dev/blog/go-fonts", Text: tidy(readme)})
			}
		}
	}
	return deps, nil
}

// goVersion is the Go version of go.mod's go directive (the toolchain CI
// builds releases with), so the page does not depend on the local Go.
func goVersion() string {
	b, err := os.ReadFile("go.mod")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "go "); ok {
			return "go" + strings.TrimSpace(v)
		}
	}
	return ""
}

func goCmd(args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// modDir is the module's directory in the module cache, downloading it if
// needed.
func modDir(path, version string) (string, error) {
	if dir := filepath.Join(modCache(), filepath.FromSlash(escapeModPath(path)+"@"+version)); isDir(dir) {
		return dir, nil
	}
	out, err := goCmd("mod", "download", "-json", path+"@"+version)
	if err != nil {
		return "", err
	}
	var info struct{ Dir, Error string }
	if err := json.Unmarshal(out, &info); err != nil {
		return "", err
	}
	if info.Error != "" || info.Dir == "" {
		return "", fmt.Errorf("go mod download %s@%s: %s", path, version, info.Error)
	}
	return info.Dir, nil
}

// licenceText is the module's LICENSE (or COPYING) file followed by its
// NOTICE file, if it has one.
func licenceText(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var lic, notice []string
	for _, e := range entries {
		n := strings.ToUpper(e.Name())
		if e.IsDir() {
			continue
		}
		switch {
		case strings.HasPrefix(n, "LICENSE"), strings.HasPrefix(n, "LICENCE"), strings.HasPrefix(n, "COPYING"):
			lic = append(lic, e.Name())
		case strings.HasPrefix(n, "NOTICE"):
			notice = append(notice, e.Name())
		}
	}
	if len(lic) == 0 {
		return "", errors.New("no LICENSE file")
	}
	sort.Strings(lic)
	sort.Strings(notice)
	var parts []string
	for _, n := range append(lic, notice...) {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return "", err
		}
		parts = append(parts, tidy(b))
	}
	return strings.Join(parts, "\n\n"), nil
}

// goRoot is $GOROOT, or the root of the go command on PATH.
func goRoot() string {
	if r := os.Getenv("GOROOT"); r != "" {
		return r
	}
	if p, err := exec.LookPath("go"); err == nil {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		if r := filepath.Dir(filepath.Dir(p)); isDir(filepath.Join(r, "src", "runtime")) {
			return r
		}
	}
	out, _ := goCmd("env", "GOROOT")
	return strings.TrimSpace(string(out))
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// modCache is GOMODCACHE, or its default GOPATH/pkg/mod.
func modCache() string {
	if c := os.Getenv("GOMODCACHE"); c != "" {
		return c
	}
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		home, _ := os.UserHomeDir()
		gopath = filepath.Join(home, "go")
	}
	return filepath.Join(strings.Split(gopath, string(os.PathListSeparator))[0], "pkg", "mod")
}

// escapeModPath is the module cache's case encoding: "!" plus the lower
// case letter for each upper case letter.
func escapeModPath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func tidy(b []byte) string {
	return strings.Trim(normalizeNL(string(b)), "\n")
}

// spdx names the licence of a licence text by its tell-tale sentences.
func spdx(t string) string {
	has := func(s string) bool { return strings.Contains(t, s) }
	var ids []string
	if has("Permission is hereby granted, free of charge") {
		ids = append(ids, "MIT")
	}
	if has("Apache License") && has("Version 2.0") {
		ids = append(ids, "Apache-2.0")
	}
	if has("Redistribution and use in source and binary forms") {
		if has("Neither the name") || has("may be used to endorse") {
			ids = append(ids, "BSD-3-Clause")
		} else {
			ids = append(ids, "BSD-2-Clause")
		}
	}
	if len(ids) == 0 {
		return "see text"
	}
	return strings.Join(ids, " and ")
}

// siteFonts lists the web fonts under site/assets/fonts and their licence
// files (OFL.txt and the like).
func siteFonts() []fontLicence {
	dir := filepath.FromSlash("site/assets/fonts")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []fontLicence
	var lic []fontLicence
	for _, e := range entries {
		n := e.Name()
		switch strings.ToLower(filepath.Ext(n)) {
		case ".woff2", ".woff", ".ttf", ".otf":
			out = append(out, fontLicence{File: n})
		case ".txt", ".md":
			b, err := os.ReadFile(filepath.Join(dir, n))
			if err == nil {
				lic = append(lic, fontLicence{License: n, Text: tidy(b)})
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return append(out, lic...)
}
