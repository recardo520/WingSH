package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
)

func (c *cli) fileCommand(fs *flag.FlagSet, command string) func([]string) error {
	connection := fs.String("connection", "", "Connection ID")
	sudoSecret := fs.String("sudo-secret", "", "Vault password key for privileged text file access")
	environment := fs.String("environment", "", "Vault environment for --sudo-secret")
	runAs := fs.String("run-as", "root", "Privileged file identity")
	var file, out, key, sha string
	var binary bool
	var mode uint
	if command == "file get" {
		fs.StringVar(&out, "out", "", "New local path; never overwrites an existing file")
	}
	fs.StringVar(&key, "idempotency-key", "", "Submission idempotency key")
	if command != "file rollback" {
		fs.StringVar(&sha, "if-sha256", "", "Require a matching remote SHA-256 before proceeding")
	}
	if command == "file get" || command == "file put" {
		fs.BoolVar(&binary, "binary", false, "Binary mode")
	}
	if command == "file put" || command == "file patch" {
		fs.StringVar(&file, "file", "", "Local file; - reads stdin")
	}
	if command == "file put" {
		fs.UintVar(&mode, "mode", 0, "New file permissions (default 0600)")
	}
	return func(args []string) error {
		privileged := *sudoSecret != ""
		if command == "file get" && !privileged && present(fs, "idempotency-key") {
			return invalid("--idempotency-key on file get requires --sudo-secret")
		}
		if privileged != (*environment != "") || !privileged && present(fs, "run-as") {
			return invalid("--sudo-secret and --environment are required together; --run-as requires them")
		}
		if privileged && (binary || out != "") {
			return invalid("Privileged files support text only and return a job receipt; read the FilePage from job output")
		}
		if mode > 0777 {
			return invalid("Mode must be 0001-0777; 0 preserves existing permissions or defaults to 0600")
		}
		if len(args) != 2 || strings.TrimSpace(args[0]) == "" || strings.TrimSpace(args[1]) == "" {
			return invalid("Usage: file get|put|patch HOST /absolute/path or file rollback HOST CHANGE_ID")
		}
		if present(fs, "if-sha256") && !protocol.ValidSHA256(sha) {
			return invalid("--if-sha256 requires 64 lowercase hexadecimal digits")
		}
		// Only the core can validate a path after restoring a protected alias.
		if command != "file rollback" && (!utf8.ValidString(args[1]) || strings.ContainsAny(args[1], "\x00\r\n") || !protocol.ValidRemoteFile(args[1]) && !strings.HasPrefix(args[1], "sx-")) {
			return invalid("Expected a canonical absolute remote file path or privacy alias")
		}
		if command == "file get" && binary && out == "" {
			return invalid("Binary downloads require --out LOCAL_PATH")
		}
		if err := checkDestination(out); err != nil {
			return err
		}
		var source *os.File
		var text []byte
		if command == "file put" || command == "file patch" {
			if file == "" {
				return invalid("Provide content with --file PATH or --file -")
			}
			if binary && file != "-" {
				var err error
				source, err = os.Open(file)
				if err != nil {
					return invalid(fmt.Sprintf("Cannot read input file: %v", err))
				}
				defer source.Close()
				info, err := source.Stat()
				if err != nil {
					return err
				}
				if info.IsDir() {
					return invalid("Upload source cannot be a directory")
				}
			} else if !binary {
				var err error
				text, err = c.readFile(file, protocol.MaxTextFileBytes)
				if err != nil {
					return err
				}
				// JSON would silently replace invalid UTF-8 and omit an empty
				// patch, making it indistinguishable from an intentional empty put.
				if !utf8.Valid(text) {
					return invalid("Text must be valid UTF-8")
				}
				if command == "file patch" && len(text) == 0 {
					return invalid("Patch cannot be empty; skip unchanged files")
				}
			}
		}
		if err := c.ensureWorkspace(); err != nil {
			return err
		}
		method := "file.read"
		lookupKey := ""
		if command != "file get" || privileged {
			lookupKey = key
			if key == "" {
				key = protocol.ID("file")
			}
			method = "file.change.create"
			if command == "file rollback" {
				method = "file.rollback"
			}
			c.operationKey = key
			fmt.Fprintln(c.errOut, "idempotency_key="+key)
		}
		if privileged {
			if err := c.requireCapability(protocol.FilePrivilegeCapability); err != nil {
				return err
			}
			method = "file.privileged"
		}
		conn, reused, err := c.priorConnection(lookupKey, args[0], contextValue(*connection, present(fs, "connection"), "WINGSH_CONNECTION", ""))
		if err == nil && !reused {
			conn, err = c.selectConnection(args[0], *connection, connectionOptions{explicit: present(fs, "connection"), requireReady: true, method: method, key: key})
		}
		if err != nil {
			return err
		}
		p := protocol.FileParams{ConnectionID: conn.ID, ConnectRequestID: conn.ConnectRequestID, WorkspaceID: c.workspaceID(), Path: args[1], Binary: binary, ExpectedSHA256: sha, Mode: uint32(mode)}
		if command == "file get" && !privileged {
			return c.downloadFile(p, out)
		}
		p.IdempotencyKey = key
		var job protocol.Job
		if privileged {
			p.Action = strings.TrimPrefix(command, "file ")
			p.SudoSecret, p.SudoEnvironment, p.RunAs = *sudoSecret, *environment, *runAs
			if p.Action == "rollback" {
				p.ID, p.Path = args[1], ""
			} else if p.Action == "patch" {
				p.Patch = string(text)
			} else if p.Action == "put" {
				p.Text = string(text)
			}
			err = c.call("file.privileged", p, &job, time.Minute)
		} else if command == "file rollback" {
			p.ID = args[1]
			p.Path = ""
			err = c.call("file.rollback", p, &job, time.Minute)
		} else if binary {
			var reader io.Reader = c.in
			if source != nil {
				reader = source
			}
			job, err = c.uploadBinary(p, reader, source)
		} else {
			if command == "file patch" {
				p.Patch = string(text)
			} else {
				p.Text = string(text)
			}
			err = c.call("file.change.create", p, &job, time.Minute)
		}
		if err != nil {
			return err
		}
		return c.emitJobReceipt(job, func() error {
			if job.AuditWarning != nil || job.Terminal() {
				return c.jobMeta(job)
			}
			if job.State == "pending_approval" {
				fmt.Fprintf(c.errOut, "job_id=%s state=%s: review the %s in Desktop, then check wingsh job %s --wait\n", job.ID, job.State, map[bool]string{true: "file hash and size", false: "file diff"}[binary], job.ID)
				return nil
			}
			fmt.Fprintf(c.errOut, "job_id=%s state=%s: file change submitted; check wingsh job %s --wait\n", job.ID, job.State, job.ID)
			return nil
		})
	}
}

func (c *cli) downloadFile(p protocol.FileParams, out string) error {
	var page protocol.FilePage
	if err := c.call("file.read", p, &page, protocol.PrivacyReadTimeout); err != nil {
		return err
	}
	if !p.Binary {
		if !protocol.ValidSHA256(page.SHA256) {
			return protocol.Fail("PROTOCOL_MISMATCH", "Invalid remote file hash")
		}
		if page.HasMore {
			return protocol.Fail("PROTOCOL_MISMATCH", "Incomplete text file response")
		}
		if out != "" {
			if err := saveReport(out, page.Text); err != nil {
				return err
			}
			if !c.json {
				return nil
			}
			sum := sha256.Sum256([]byte(page.Text))
			return c.savedFile(out, page, int64(len(page.Text)), hex.EncodeToString(sum[:]))
		}
		return c.emit(page, func() error { _, e := io.WriteString(c.out, page.Text); return e })
	}
	f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(out)
		}
	}()
	checksum := sha256.New()
	expected, total, received := page.SHA256, page.Size, int64(0)
	if !protocol.ValidSHA256(expected) || total < 0 || total > protocol.MaxFileBytes {
		return protocol.Fail("PROTOCOL_MISMATCH", "Invalid download size or hash")
	}
	for {
		received += int64(len(page.Data))
		if page.HasMore && (len(page.Data) == 0 || received >= total) || page.Size != total || page.SHA256 != expected || received > total || page.NextAfter != received {
			return protocol.Fail("PROTOCOL_MISMATCH", "Inconsistent download chunk size, offset or hash")
		}
		checksum.Write(page.Data)
		if _, e = f.Write(page.Data); e != nil {
			return e
		}
		if !page.HasMore {
			break
		}
		p.After = page.NextAfter
		p.ExpectedSHA256 = page.SHA256
		page = protocol.FilePage{}
		if e = c.call("file.read", p, &page, protocol.PrivacyReadTimeout); e != nil {
			return e
		}
	}
	if received != total || hex.EncodeToString(checksum.Sum(nil)) != expected {
		return protocol.Fail("PROTOCOL_MISMATCH", "Download SHA-256 mismatch")
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	ok = true
	if c.json {
		return c.savedFile(out, page, received, expected)
	}
	fmt.Fprintln(c.errOut, "Saved: ", out)
	return nil
}

// The remote digest guards a future write. The local digest covers the bytes
// actually saved, which may contain privacy aliases instead of original text.
func (c *cli) savedFile(path string, page protocol.FilePage, size int64, digest string) error {
	return c.emit(map[string]any{"path": path, "saved_bytes": size, "remote_sha256": page.SHA256, "saved_sha256": digest, "redacted": page.Redacted || c.redacted, "model_partial": page.ModelPartial}, nil)
}
