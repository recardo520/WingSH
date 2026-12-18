package cli

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"

	"wingsh/internal/platform"
	"wingsh/internal/protocol"
)

func (c *cli) uploadBinary(p protocol.FileParams, input io.Reader, file *os.File) (protocol.Job, error) {
	source, size, hash, closeSource, err := binaryUploadSource(c.ctx, input, file)
	if err != nil {
		return protocol.Job{}, err
	}
	defer closeSource()
	var view protocol.UploadView
	up := protocol.UploadParams{FileParams: p, TotalSize: size, SHA256: hash}
	if err = c.call("file.upload.init", up, &view, 30*time.Second); err != nil {
		return protocol.Job{}, err
	}
	if view.ID == "" || view.Received < 0 || view.Received > size {
		return protocol.Job{}, protocol.Fail("PROTOCOL_MISMATCH", "Invalid upload session or acknowledged offset")
	}
	fmt.Fprintln(c.errOut, "upload_id="+view.ID)
	if seeker, ok := source.(io.Seeker); ok {
		_, err = seeker.Seek(view.Received, io.SeekStart)
	} else {
		_, err = io.CopyN(io.Discard, source, view.Received)
	}
	if err != nil {
		return protocol.Job{}, err
	}
	buf := make([]byte, protocol.UploadChunkBytes)
	lastLog := time.Now()
	for offset := view.Received; offset < size; {
		if err = c.ctx.Err(); err != nil {
			return protocol.Job{}, err
		}
		n := min(int64(len(buf)), size-offset)
		if _, err = io.ReadFull(source, buf[:n]); err != nil {
			return protocol.Job{}, err
		}
		id := view.ID
		if err = c.call("file.upload.chunk", protocol.UploadParams{FileParams: p, UploadID: id, Offset: offset, Data: buf[:n]}, &view, uploadChunkTimeout); err != nil {
			return protocol.Job{}, err
		}
		if view.ID != id || view.Received != offset+n {
			return protocol.Job{}, protocol.Fail("PROTOCOL_MISMATCH", "Upload cursor or session mismatch")
		}
		offset = view.Received
		if time.Since(lastLog) >= time.Second || offset == size {
			fmt.Fprintf(c.errOut, "staged_bytes=%d total_bytes=%d\n", offset, size)
			lastLog = time.Now()
		}
	}
	var job protocol.Job
	err = c.call("file.upload.commit", protocol.UploadParams{FileParams: p, UploadID: view.ID}, &job, 2*time.Minute)
	return job, err
}

const uploadChunkTimeout = 120 * time.Second

type contextUploadReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextUploadReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(b)
}

// Named regular files are hashed and rewound, never loaded in full. Stdin uses
// an encrypted temporary stream, with its key retained only for this invocation.
func binaryUploadSource(ctx context.Context, input io.Reader, file *os.File) (io.Reader, int64, string, func(), error) {
	h := sha256.New()
	if file != nil {
		before, err := file.Stat()
		if err != nil {
			return nil, 0, "", func() {}, err
		}
		if before.Mode().IsRegular() {
			n, err := io.CopyBuffer(h, contextUploadReader{ctx, file}, make([]byte, 64<<10))
			if err != nil {
				return nil, 0, "", func() {}, err
			}
			after, err := file.Stat()
			if err != nil {
				return nil, 0, "", func() {}, err
			}
			if n != before.Size() || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				return nil, 0, "", func() {}, protocol.Fail("FILE_CONFLICT", "Local source changed during hashing")
			}
			_, err = file.Seek(0, io.SeekStart)
			return file, n, hex.EncodeToString(h.Sum(nil)), func() {}, err
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, 0, "", func() {}, err
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return nil, 0, "", func() {}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, 0, "", func() {}, err
	}
	tmp, err := os.CreateTemp("", "wingsh-upload-*")
	if err != nil {
		return nil, 0, "", func() {}, err
	}
	closeSource := func() { tmp.Close(); os.Remove(tmp.Name()) }
	if err = platform.RestrictPrivatePath(tmp.Name(), false); err != nil {
		closeSource()
		return nil, 0, "", func() {}, err
	}
	fail := func(err error) (io.Reader, int64, string, func(), error) {
		closeSource()
		return nil, 0, "", func() {}, err
	}
	buf := make([]byte, protocol.UploadChunkBytes)
	var size int64
	for {
		n, readErr := io.ReadFull(contextUploadReader{ctx, input}, buf)
		if n > 0 {
			nonce := make([]byte, aead.NonceSize())
			if _, err = rand.Read(nonce); err != nil {
				return fail(err)
			}
			sealed := aead.Seal(nonce, nonce, buf[:n], []byte(fmt.Sprint(size)))
			var frame [4]byte
			binary.BigEndian.PutUint32(frame[:], uint32(len(sealed)))
			if _, err = tmp.Write(frame[:]); err != nil {
				return fail(err)
			}
			if _, err = tmp.Write(sealed); err != nil {
				return fail(err)
			}
			h.Write(buf[:n])
			size += int64(n)
		}
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			break
		}
		if readErr != nil {
			return fail(readErr)
		}
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return fail(err)
	}
	return &stdinUploadReader{file: tmp, aead: aead}, size, hex.EncodeToString(h.Sum(nil)), closeSource, nil
}

type stdinUploadReader struct {
	file   *os.File
	aead   cipher.AEAD
	plain  []byte
	offset int64
}

func (r *stdinUploadReader) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if len(r.plain) == 0 {
		var frame [4]byte
		if _, err := io.ReadFull(r.file, frame[:]); err != nil {
			return 0, err
		}
		size := int(binary.BigEndian.Uint32(frame[:]))
		if size < r.aead.NonceSize()+r.aead.Overhead() || size > protocol.UploadChunkBytes+r.aead.NonceSize()+r.aead.Overhead() {
			return 0, protocol.Fail("PROTOCOL_MISMATCH", "Invalid local staging chunk")
		}
		sealed := make([]byte, size)
		if _, err := io.ReadFull(r.file, sealed); err != nil {
			return 0, err
		}
		var err error
		r.plain, err = r.aead.Open(nil, sealed[:r.aead.NonceSize()], sealed[r.aead.NonceSize():], []byte(fmt.Sprint(r.offset)))
		if err != nil {
			return 0, err
		}
	}
	n := copy(b, r.plain)
	clear(r.plain[:n])
	r.plain = r.plain[n:]
	r.offset += int64(n)
	return n, nil
}
