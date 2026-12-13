package privacymodel

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Keep the helper for this desktop build independent of subsequent bundle
// replacements. Every copy and every launch must match the embedded digest.
func (m *Manager) prepareWorker() error {
	if m.workerSource == "" {
		return m.verifyWorker()
	}
	if _, err := os.Lstat(m.workerPath); err == nil {
		return m.verifyWorker()
	} else if !os.IsNotExist(err) {
		return modelFailure("worker_unreadable", "隐私模型组件缓存无法读取；请检查本机存储权限后重试原读取")
	}
	info, err := os.Lstat(m.workerSource)
	if err != nil || !info.Mode().IsRegular() {
		return modelFailure("worker_missing", "应用内的隐私模型组件缺失或无效；请修复应用安装后重试原读取")
	}
	source, err := os.Open(m.workerSource)
	if err != nil {
		return modelFailure("worker_unreadable", "应用内的隐私模型组件无法读取；请修复应用安装后重试原读取")
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return modelFailure("worker_integrity_mismatch", "隐私模型组件在读取期间发生变化；请重新打开 WingSH 后重试原读取")
	}
	if err = os.MkdirAll(filepath.Dir(m.workerPath), 0700); err != nil {
		return modelFailure("worker_cache_failed", "无法创建隐私模型组件缓存；请检查本机存储空间和权限后重试原读取")
	}
	copy, err := os.CreateTemp(filepath.Dir(m.workerPath), ".worker-*")
	if err != nil {
		return modelFailure("worker_cache_failed", "无法保存隐私模型组件；请检查本机存储空间和权限后重试原读取")
	}
	defer os.Remove(copy.Name())
	digest := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(copy, digest), io.LimitReader(source, opened.Size()+1))
	if copyErr == nil && (n != opened.Size() || fmt.Sprintf("%x", digest.Sum(nil)) != m.workerHash) {
		copy.Close()
		return modelFailure("worker_integrity_mismatch", "应用内的隐私模型组件与当前进程版本不匹配，已阻止启动；请重新打开 WingSH 或修复应用安装")
	}
	if copyErr == nil {
		copyErr = copy.Chmod(0500)
	}
	if copyErr == nil {
		copyErr = copy.Sync()
	}
	closeErr := copy.Close()
	if copyErr != nil || closeErr != nil {
		return modelFailure("worker_cache_failed", "隐私模型组件保存失败；请检查本机存储空间和权限后重试原读取")
	}
	if err = os.Rename(copy.Name(), m.workerPath); err != nil {
		return modelFailure("worker_cache_failed", "隐私模型组件缓存发布失败；请检查本机存储权限后重试原读取")
	}
	return m.verifyWorker()
}
