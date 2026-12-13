package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type module struct {
	Path, Version, Dir string
	Main               bool
}

func licenseFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		if !e.IsDir() && (strings.HasPrefix(n, "license") || strings.HasPrefix(n, "licence") || strings.HasPrefix(n, "copying") || strings.HasPrefix(n, "notice")) {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	return files, nil
}
func appendLicenses(out *bytes.Buffer, label, dir string) error {
	files, err := licenseFiles(dir)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("未找到 %s 的许可证文件，停止生成分发文件", label)
	}
	fmt.Fprintf(out, "\n\n=== %s ===\n", label)
	for _, file := range files {
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "\n--- %s ---\n%s\n", file, b)
	}
	return nil
}
func run() error {
	output := flag.String("out", "bin/THIRD_PARTY_NOTICES.txt", "输出位置")
	flag.Parse()
	goBinary := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		goBinary += ".exe"
	}
	modules := map[string]module{}
	for _, target := range []struct {
		os, arch string
		packages []string
	}{{runtime.GOOS, runtime.GOARCH, []string{"./cmd/desktop", "./cmd/wingsh", "./cmd/privacy-worker"}}, {"windows", "amd64", []string{"./cmd/desktop", "./cmd/wingsh", "./cmd/privacy-worker"}}, {"linux", "amd64", []string{"./cmd/privacy-worker"}}} {
		args := append([]string{"list", "-deps", "-json", "-tags", "production"}, target.packages...)
		cmd := exec.Command(goBinary, args...)
		cmd.Env = append(os.Environ(), "GOOS="+target.os, "GOARCH="+target.arch)
		if target.os != runtime.GOOS {
			cmd.Env = append(cmd.Env, "CGO_ENABLED=0")
		}
		data, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("读取 %s 依赖: %w", target.os, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		for {
			var p struct{ Module *module }
			if err = decoder.Decode(&p); err == io.EOF {
				break
			} else if err != nil {
				return err
			}
			if p.Module != nil && !p.Module.Main {
				modules[p.Module.Path] = *p.Module
			}
		}
	}
	var out bytes.Buffer
	license, err := os.ReadFile("LICENSE")
	if err != nil {
		return err
	}
	out.WriteString("WingSH\nCopyright (c) 2026 WingSH contributors\nSPDX-License-Identifier: GPL-3.0-only\n\n")
	out.Write(license)
	out.WriteString("\nThird-party notices\n")
	if err := appendLicenses(&out, "AI tool icons (cc-switch)", "frontend/src/shared/assets/ai-tools"); err != nil {
		return err
	}
	paths := make([]string, 0, len(modules))
	for name := range modules {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	for _, name := range paths {
		m := modules[name]
		if m.Dir == "" {
			return fmt.Errorf("缺少模块 %s 的源码，请先 go mod download all", m.Path)
		}
		if err := appendLicenses(&out, m.Path+" "+m.Version, m.Dir); err != nil {
			return err
		}
	}
	npm := "npm"
	if runtime.GOOS == "windows" {
		npm = "npm.cmd"
	}
	cmd := exec.Command(npm, "ls", "--omit=dev", "--parseable", "--all")
	cmd.Dir = "frontend"
	data, err := cmd.Output()
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	seen := map[string]bool{}
	for _, dir := range lines[1:] {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		var p struct {
			Name       string `json:"name"`
			Version    string `json:"version"`
			License    string `json:"license"`
			Author     any    `json:"author"`
			Repository any    `json:"repository"`
		}
		b, e := os.ReadFile(filepath.Join(dir, "package.json"))
		if e != nil {
			return e
		}
		if e = json.Unmarshal(b, &p); e != nil {
			return e
		}
		// npm's Wails runtime omits the license file from its published files.
		// It is the same MIT-licensed repository and must match the pinned Go tag.
		if p.Name == "@wailsio/runtime" {
			m, ok := modules["github.com/wailsapp/wails/v3"]
			if !ok || m.Version != "v"+p.Version {
				return fmt.Errorf("Wails Go/runtime 版本不一致，无法确定许可证来源")
			}
			dir = m.Dir
		}
		files, fErr := licenseFiles(dir)
		if fErr != nil {
			return fErr
		}
		if len(files) == 0 && p.License == "MIT" {
			// Some transitive npm packages declare "license": "MIT" in package.json
			// while omitting the LICENSE file from their published "files" list.
			fmt.Fprintf(&out, "\n\n=== %s %s ===\n\n--- package.json (SPDX: MIT) ---\nMIT License\nAuthor: %v\nRepository: %v\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the \"Software\"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:\n\nThe above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.\n", p.Name, p.Version, p.Author, p.Repository)
			continue
		}
		if e = appendLicenses(&out, p.Name+" "+p.Version, dir); e != nil {
			return e
		}
	}
	if err = os.MkdirAll(filepath.Dir(*output), 0755); err != nil {
		return err
	}
	return os.WriteFile(*output, out.Bytes(), 0644)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
