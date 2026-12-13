package privacymodel

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

const (
	modelChunkBytes       = 4 << 10
	modelOverlapBytes     = 1 << 10
	detectionCacheBytes   = 4 << 20
	detectionCacheEntries = 1024
)

// Cache only digests and byte ranges. Plaintext lives in the caller's request,
// never in the cache or on disk. Pending entries also coalesce concurrent reads.
type detectionEntry struct {
	done  chan struct{}
	spans []redact.Span
	err   error
	used  uint64
	bytes int
}

func modelTimeout() *protocol.Error {
	err := protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "模型检测预算已耗尽；未完成部分仅经过规则检测")
	err.Details["reason"] = "timeout"
	return err
}

func inferenceTimedOut(err error) bool {
	var failure *protocol.Error
	return errors.As(err, &failure) && failure.Details["reason"] == "timeout"
}

// Each chunk releases the worker gate. A queued short read can therefore run
// between chunks of a large log. Loading/integrity failures always block;
// inference timeouts retain completed spans and explicitly report partial work.
func (m *Manager) DetectPartial(ctx context.Context, text string) (redact.ModelDetection, error) {
	var result redact.ModelDetection
	if len(text) > 512<<10 || !utf8.ValidString(text) {
		return result, unavailable()
	}
	// Check even on cache hits: cached detections cannot hide a dead worker or
	// an incomplete installation. Cold startup has a separate bounded budget.
	if err := m.Check(ctx); err != nil {
		return result, err
	}
	m.mu.Lock()
	wait := m.inferenceBudget
	if time.Now().Before(m.behindUntil) {
		wait = min(wait, 2*time.Second)
	}
	m.mu.Unlock()
	budget, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for start := 0; start < len(text); {
		end := modelChunkEnd(text, start)
		spans, err := m.detectPiece(budget, text[start:end])
		if err != nil {
			if ctx.Err() != nil || m.ctx.Err() != nil {
				return redact.ModelDetection{}, unavailable()
			}
			if !inferenceTimedOut(err) && !errors.Is(budget.Err(), context.DeadlineExceeded) {
				return redact.ModelDetection{}, err
			}
			result.Partial = true
			break
		}
		for _, span := range spans {
			span.Start += start
			span.End += start
			result.Spans = append(result.Spans, span)
		}
		if end == len(text) {
			break
		}
		start = end - modelOverlapBytes
		for !utf8.RuneStart(text[start]) {
			start++
		}
	}
	m.mu.Lock()
	if result.Partial {
		m.behindUntil = time.Now().Add(time.Minute)
		m.status.Detail = "模型检测超时；已保留完成的识别，剩余文本仅由规则保护"
	} else {
		m.status.Detail = ""
	}
	m.mu.Unlock()
	return result, nil
}

// Prefer a content landmark near a word boundary. The overlap supplies context
// on both sides; UTF-8 byte offsets remain relative to each original piece.
func modelChunkEnd(text string, start int) int {
	end := min(start+modelChunkBytes, len(text))
	if end == len(text) {
		return end
	}
	cut := 0
	var hash, power uint64 = 0, 1
	const window = 64
	for range window {
		power *= 257
	}
	for i := start; i < end; i++ {
		hash = hash*257 + uint64(text[i]) + 1
		if i-start >= window {
			hash -= (uint64(text[i-window]) + 1) * power
		}
		if i-start >= modelChunkBytes/2 && (text[i] == '\n' || text[i] == ' ') {
			cut = i + 1
			if hash&255 == 0 {
				return cut
			}
		}
	}
	if cut > 0 {
		return cut
	}
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return end
}

func (m *Manager) detectPiece(ctx context.Context, text string) ([]redact.Span, error) {
	key := sha256.Sum256([]byte(text))
	m.detectionMu.Lock()
	m.detectionClock++
	if entry := m.detections[key]; entry != nil {
		entry.used = m.detectionClock
		m.detectionMu.Unlock()
		select {
		case <-entry.done:
			return append([]redact.Span(nil), entry.spans...), entry.err
		case <-ctx.Done():
			return nil, modelTimeout()
		}
	}
	// Evict completed entries only. Pending work is bounded by IPC admission
	// and the worker queue, and is never orphaned by cache eviction.
	for len(m.detections) >= detectionCacheEntries || m.detectionBytes >= detectionCacheBytes {
		var oldest *detectionEntry
		var victim [32]byte
		for k, entry := range m.detections {
			select {
			case <-entry.done:
				if oldest == nil || entry.used < oldest.used {
					oldest, victim = entry, k
				}
			default:
			}
		}
		if oldest == nil {
			m.detectionMu.Unlock()
			return nil, modelTimeout()
		}
		delete(m.detections, victim)
		m.detectionBytes -= oldest.bytes
	}
	entry := &detectionEntry{done: make(chan struct{}), used: m.detectionClock}
	m.detections[key] = entry
	m.detectionMu.Unlock()
	// A reader exhausting its overall budget does not kill healthy inference.
	// The bounded worker finishes this piece for the next reader's cache. App
	// shutdown still cancels and reaps it, and errors are never cached as hits.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.finishPiece(key, entry, nil, unavailable())
		return nil, unavailable()
	}
	m.workers.Add(1)
	m.mu.Unlock()
	text = strings.Clone(text)
	go func() {
		defer m.workers.Done()
		spans, err := m.operation(m.ctx, &text)
		for _, span := range spans {
			if span.Start < 0 || span.End <= span.Start || span.End > len(text) || !utf8.RuneStart(text[span.Start]) || span.End < len(text) && !utf8.RuneStart(text[span.End]) {
				err = unavailable()
				break
			}
		}
		m.finishPiece(key, entry, spans, err)
	}()
	select {
	case <-entry.done:
		return append([]redact.Span(nil), entry.spans...), entry.err
	case <-ctx.Done():
		return nil, modelTimeout()
	}
}

func (m *Manager) finishPiece(key [32]byte, entry *detectionEntry, spans []redact.Span, err error) {
	m.detectionMu.Lock()
	entry.err = err
	if err == nil {
		entry.spans = append([]redact.Span(nil), spans...)
		entry.bytes = 128 + len(spans)*48
		m.detectionBytes += entry.bytes
	} else {
		delete(m.detections, key)
	}
	close(entry.done)
	m.detectionMu.Unlock()
}
