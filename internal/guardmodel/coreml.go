package guardmodel

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed assets/program.mlmodel
var coreMLProgram []byte

// CoreMLCacheVersion changes whenever the generated program or weight layout
// changes. Caches contain public model weights, never inference inputs.
func CacheVersion() string {
	return fmt.Sprintf("%x", sha256.Sum256(append(append([]byte{}, coreMLProgram...), layoutBytes...)))[:20]
}

func openCoreML(w *weights, cache string) (*nativeModel, error) {
	if !nativeAvailable() {
		return nil, fmt.Errorf("Core ML unavailable on this build")
	}
	path := filepath.Join(cache, CacheVersion()+".mlmodelc")
	if _, err := os.Lstat(path); err == nil {
		if err = verifyCompiled(path); err != nil {
			return nil, fmt.Errorf("Core ML cache integrity failed; repair the model: %w", err)
		}
		m, err := nativeOpen(path)
		if err != nil {
			return nil, fmt.Errorf("Core ML cache is invalid; repair the model: %w", err)
		}
		return m, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(cache, ".compile-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	pkg := filepath.Join(stage, "Guard.mlpackage")
	data := filepath.Join(pkg, "Data", "com.apple.CoreML")
	if err = os.MkdirAll(filepath.Join(data, "weights"), 0700); err != nil {
		return nil, err
	}
	manifest := map[string]any{"fileFormatVersion": "1.0.0", "rootModelIdentifier": "c572b351-f7bf-47f4-831a-77a36721b5ae", "itemInfoEntries": map[string]any{
		"c572b351-f7bf-47f4-831a-77a36721b5ae": map[string]string{"author": "com.apple.CoreML", "description": "CoreML Model Specification", "name": "model.mlmodel", "path": "com.apple.CoreML/model.mlmodel"},
		"df147e8c-b3c8-4f6f-9fe0-342e5aa82138": map[string]string{"author": "com.apple.CoreML", "description": "CoreML Model Weights", "name": "weights", "path": "com.apple.CoreML/weights"},
	}}
	body, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(pkg, "Manifest.json"), body, 0600); err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(data, "model.mlmodel"), coreMLProgram, 0600); err != nil {
		return nil, err
	}
	blob, err := w.coreMLBlob()
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(data, "weights", "weight.bin"), blob, 0600); err != nil {
		return nil, err
	}
	compiled := filepath.Join(stage, "compiled.mlmodelc")
	if err = nativeCompile(pkg, compiled); err != nil {
		return nil, err
	}
	if err = recordCompiled(compiled); err != nil {
		return nil, err
	}
	// Core ML's device cache is keyed by the full model path. Load only after
	// publication so compilation staging directories never get execution caches.
	if err = os.Rename(compiled, path); err != nil {
		// Another process may have published the same version while we compiled.
		// Reuse it only after checking its complete inventory.
		if verifyErr := verifyCompiled(path); verifyErr != nil {
			return nil, fmt.Errorf("publish Core ML cache: %w (destination: %v)", err, verifyErr)
		}
	}
	return nativeOpen(path)
}

type cacheFile struct {
	Size int64
	SHA  string
}
type cacheInventory struct {
	Version string
	Files   map[string]cacheFile
}

const inventoryName = "wingsh-integrity.json"

func compiledFiles(path string) (map[string]cacheFile, error) {
	stat, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !stat.IsDir() || stat.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("invalid compiled cache root")
	}
	files := map[string]cacheFile{}
	err = filepath.WalkDir(path, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(path, name)
		if err != nil {
			return err
		}
		if relative == inventoryName {
			return nil
		}
		stat, err := d.Info()
		if err != nil {
			return err
		}
		if !stat.Mode().IsRegular() {
			return fmt.Errorf("invalid compiled cache entry")
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		hash := sha256.New()
		n, readErr := io.Copy(hash, f)
		closeErr := f.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		files[filepath.ToSlash(relative)] = cacheFile{n, fmt.Sprintf("%x", hash.Sum(nil))}
		return nil
	})
	return files, err
}
func recordCompiled(path string) error {
	files, err := compiledFiles(path)
	if err != nil {
		return err
	}
	body, err := json.Marshal(cacheInventory{CacheVersion(), files})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(path, inventoryName), body, 0600)
}
func verifyCompiled(path string) error {
	data, err := os.ReadFile(filepath.Join(path, inventoryName))
	if err != nil {
		return err
	}
	var inventory cacheInventory
	if err = json.Unmarshal(data, &inventory); err != nil {
		return err
	}
	if inventory.Version != CacheVersion() {
		return fmt.Errorf("compiled model version mismatch")
	}
	files, err := compiledFiles(path)
	if err != nil {
		return err
	}
	if len(files) != len(inventory.Files) || len(files) == 0 {
		return fmt.Errorf("compiled cache inventory mismatch")
	}
	for name, file := range files {
		if file != inventory.Files[name] {
			return fmt.Errorf("compiled cache checksum mismatch")
		}
	}
	return nil
}
