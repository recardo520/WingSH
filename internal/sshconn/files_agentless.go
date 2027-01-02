package sshconn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"wingsh/internal/protocol"
)

// Only built-in source enters the shell command. Send the operation and raw
// path bytes over stdin, never through the shell or the process argument list.
var metadataProbeCommand = `for py in /usr/bin/python3 /usr/local/bin/python3 /opt/homebrew/bin/python3; do
 if [ -x "$py" ]; then exec "$py" -I -c ` + Quote(safeMetadataProbe) + `; fi
done
exit 127`

func metadataProbeInput(mode, name string) []byte {
	return []byte(mode + "\x00" + name)
}

// Unsupported filesystems/tools fail closed instead of dropping attributes.
const safeMetadataProbe = `import os,sys,stat,json,hashlib,fcntl,array,ctypes,struct
mode,p=sys.stdin.buffer.read().split(b'\0',1)
target=None
if mode==b'copy': p,target,expected=p.split(b'\0')
if mode not in (b'metadata',b'hash',b'upload',b'copy',b'staging') or not p.startswith(b'/'): raise ValueError('invalid metadata probe request')
def attributes(fd,s):
 pairs=[];acl=b'';flags=0
 if sys.platform=='linux':
  for name in sorted(os.listxattr(fd)):
   value=os.getxattr(fd,name)
   pairs.append((os.fsencode(name).hex(),value.hex()))
  bits=array.array('L',[0]);fcntl.ioctl(fd,0x80086601,bits,True)
  if bits[0]&~0x80040: raise RuntimeError('immutable or unsupported filesystem flags')
  flags=bits[0]&0x40
 elif sys.platform=='darwin':
  flags=s.st_flags
  if flags&~1: raise RuntimeError('immutable or unsupported file flags')
  libc=ctypes.CDLL(None,use_errno=True)
  libc.flistxattr.restype=ctypes.c_ssize_t;libc.fgetxattr.restype=ctypes.c_ssize_t
  n=libc.flistxattr(fd,None,0,0)
  if n<0 or n>1048576: raise RuntimeError('xattr enumeration failed')
  names=ctypes.create_string_buffer(n)
  if libc.flistxattr(fd,names,n,0)!=n: raise RuntimeError('xattr names changed')
  for name in sorted(x for x in names.raw.split(b'\0') if x):
   size=libc.fgetxattr(fd,name,None,0,0,0)
   if size<0 or size>1048576: raise RuntimeError('unsupported xattr size')
   value=ctypes.create_string_buffer(size)
   if libc.fgetxattr(fd,name,value,size,0,0)!=size: raise RuntimeError('xattr changed')
   pairs.append((name.hex(),value.raw.hex()))
  attrs=struct.pack('=HHIIIII',5,0,0x00400000,0,0,0,0)
  buf=ctypes.create_string_buffer(8192)
  if libc.fgetattrlist(fd,attrs,buf,len(buf),0)!=0: raise OSError(ctypes.get_errno(),'ACL detection failed')
  length,offset,size=struct.unpack_from('=IiI',buf.raw,0)
  if length<12 or length>8192: raise RuntimeError('invalid ACL response')
  if size:
   offset+=4
   if offset<12 or size<44 or offset+size>length: raise RuntimeError('invalid ACL descriptor')
   count=struct.unpack_from('=I',buf.raw,offset+36)[0]
   if count not in (0,0xffffffff): acl=buf.raw[offset:offset+size]
 else: raise RuntimeError('metadata detection unsupported on this platform')
 encoded=json.dumps((pairs,acl.hex(),flags),separators=(',',':')).encode()
 if len(encoded)>2097152: raise RuntimeError('metadata exceeds 2 MiB')
 digest=hashlib.sha256(encoded).hexdigest() if pairs or acl or flags else ''
 unsafe=bool(acl) or any(bytes.fromhex(name)==b'system.posix_acl_access' for name,value in pairs)
 return digest,pairs,flags,unsafe
fd=os.open(p,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK)
try:
 s=os.fstat(fd)
 if not stat.S_ISREG(s.st_mode) or (s.st_uid!=os.geteuid() and os.geteuid()!=0) or s.st_nlink!=1 or s.st_mode&0o7000 or (s.st_size>16777216 and mode==b'hash'):
  raise RuntimeError('file ownership, links, type, mode or size cannot be preserved')
 digest,pairs,flags,unsafe=attributes(fd,s)
 if mode==b'staging' and (unsafe or stat.S_IMODE(s.st_mode)!=0o600): raise RuntimeError('staging ACL or mode allows additional access')
 if mode==b'copy':
  if digest.encode()!=expected: raise RuntimeError('source metadata changed')
  out=os.open(target,os.O_RDWR|os.O_NOFOLLOW|os.O_NONBLOCK)
  try:
   dest=os.fstat(out)
   if not stat.S_ISREG(dest.st_mode) or dest.st_nlink!=1 or (dest.st_dev,dest.st_ino)==(s.st_dev,s.st_ino): raise RuntimeError('invalid staging inode')
   if (dest.st_uid,dest.st_gid)!=(s.st_uid,s.st_gid): os.fchown(out,s.st_uid,s.st_gid)
   os.fchmod(out,stat.S_IMODE(s.st_mode))
   if sys.platform=='linux':
    source={bytes.fromhex(name):bytes.fromhex(value) for name,value in pairs}
    for name in os.listxattr(out):
     if os.fsencode(name) not in source: os.removexattr(out,name)
    for name,value in source.items(): os.setxattr(out,name,value)
    bits=array.array('L',[0]);fcntl.ioctl(out,0x80086601,bits,True)
    bits[0]=(bits[0]&~0x40)|flags;fcntl.ioctl(out,0x40086602,bits,True)
   else:
    libc=ctypes.CDLL(None,use_errno=True)
    if libc.fcopyfile(fd,out,None,5)!=0: raise OSError(ctypes.get_errno(),'ACL/xattr copy failed')
    if libc.fchflags(out,flags)!=0: raise OSError(ctypes.get_errno(),'file flags copy failed')
   os.fsync(out)
   if attributes(out,os.fstat(out))[0]!=digest: raise RuntimeError('metadata copy verification failed')
  finally: os.close(out)
  print('{}');sys.exit(0)
 if mode in (b'metadata',b'staging'):
  print(json.dumps(dict(uid=s.st_uid,gid=s.st_gid,mode=stat.S_IMODE(s.st_mode),attributes=digest)))
  sys.exit(0)
 h=hashlib.sha256()
 total=0
 while True:
  b=os.read(fd,65536)
  if not b: break
  total+=len(b)
  if total>16777216 and mode==b'hash': raise RuntimeError('file grew beyond size limit')
  h.update(b)
  if mode==b'upload' and total%4194304<len(b):
   print(json.dumps(dict(progress=total,size=s.st_size)),flush=True)
 after=os.fstat(fd)
 if (s.st_dev,s.st_ino,s.st_size,s.st_mtime_ns,s.st_ctime_ns)!=(after.st_dev,after.st_ino,after.st_size,after.st_mtime_ns,after.st_ctime_ns) or total!=s.st_size:
  raise RuntimeError('file changed during metadata inspection')
 if attributes(fd,after)[0]!=digest: raise RuntimeError('metadata changed while hashing')
 print(json.dumps(dict(uid=s.st_uid,gid=s.st_gid,mode=stat.S_IMODE(s.st_mode),attributes=digest,sha256=h.hexdigest(),size=total)))
finally: os.close(fd)
`

func (c *Connection) safeMetadata(ctx context.Context, name string) (*protocol.FileMetadata, string, error) {
	return c.probeFileMetadata(ctx, name, true)
}

func (c *Connection) probeFileMetadata(ctx context.Context, name string, hash bool, staging ...bool) (*protocol.FileMetadata, string, error) {
	if !protocol.ValidRemoteFile(name) {
		return nil, "", protocol.Fail("REMOTE_PATH_INVALID", "配置文件路径无效")
	}
	mode := "metadata"
	if hash {
		mode = "hash"
	}
	if len(staging) > 0 && staging[0] {
		mode = "staging"
	}
	probe := func(input []byte) ([]byte, error) { return c.controlInput(ctx, metadataProbeCommand, input, 8192) }
	if access, ok := fileAccess(ctx); ok {
		probe = func(input []byte) ([]byte, error) { return access.Probe(ctx, input, 8192) }
	}
	b, err := probe(metadataProbeInput(mode, name))
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", protocol.Fail("CAPABILITY_UNSUPPORTED", "无法可靠检测或保留文件所有权、硬链接、ACL、xattr、SELinux 上下文或文件标志；请在远端确认已安装 Python 3 或手工编辑")
	}
	var out struct {
		protocol.FileMetadata
		SHA256 string `json:"sha256"`
	}
	if err = json.Unmarshal(b, &out); err != nil || (hash && !protocol.ValidSHA256(out.SHA256)) || out.Mode == 0 || out.Mode&^0777 != 0 {
		return nil, "", protocol.Fail("PROTOCOL_MISMATCH", "远端元数据探测结果无效")
	}
	return &out.FileMetadata, out.SHA256, nil
}

// ReadEditableFile validates both bounded SFTP content and security metadata.
// Metadata is frozen in the local encrypted record and checked again on apply.
func (c *Connection) ReadEditableFile(ctx context.Context, name string) (FileSnapshot, *protocol.FileMetadata, error) {
	snapshot, err := c.ReadFile(ctx, name)
	if err != nil || !snapshot.Exists {
		return snapshot, nil, err
	}
	metadata, hash, err := c.safeMetadata(ctx, name)
	if err != nil {
		return snapshot, nil, err
	}
	if hash != snapshot.SHA256 || metadata.Mode != snapshot.Mode {
		return snapshot, nil, protocol.Fail("FILE_CONFLICT", "元数据探测期间内容或权限已变化")
	}
	return snapshot, metadata, nil
}

func sameMetadata(a, b *protocol.FileMetadata) bool { return a != nil && b != nil && *a == *b }

// Connections to the same host share a commit gate. Wait without occupying
// an SFTP channel, and retain no path names after the last commit.
var fileCommits sync.Map // [host ID, resolved path] -> chan struct{}

func lockFileCommit(ctx context.Context, host, resolved string) (func(), error) {
	key := [2]string{host, resolved}
	done := make(chan struct{})
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		active, busy := fileCommits.LoadOrStore(key, done)
		if !busy {
			return func() {
				fileCommits.Delete(key)
				close(done)
			}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-active.(chan struct{}):
		}
	}
}

// ApplyFileSFTP owns the config contract independently of desktop file transfer.
// Once Link/Rename/Remove is sent, any ambiguous error is terminal unknown.
func (c *Connection) ApplyFileSFTP(ctx context.Context, spec protocol.FileApply, candidate []byte, authorize func(func() error) error) (*protocol.FileEvidence, error) {
	if !spec.Delete && (int64(len(candidate)) != spec.Size || fileSHA(candidate) != spec.AfterSHA256) {
		return &protocol.FileEvidence{ChangeID: spec.ChangeID, State: "not_applied"}, protocol.Fail("FILE_CONFLICT", "候选内容与审批哈希不符")
	}
	return c.applyFileStream(ctx, spec, bytes.NewReader(candidate), authorize, nil)
}

// ApplyUploadSFTP shares the guarded commit path with config editing, while
// reading an encrypted spool incrementally and verifying unrestricted file sizes.
func (c *Connection) ApplyUploadSFTP(ctx context.Context, spec protocol.FileApply, source io.Reader, authorize func(func() error) error, progress func(string, int64, int64) error) (*protocol.FileEvidence, error) {
	return c.applyFileStream(ctx, spec, source, authorize, progress)
}

func (c *Connection) applyFileStream(ctx context.Context, spec protocol.FileApply, source io.Reader, authorize func(func() error) error, progress func(string, int64, int64) error) (*protocol.FileEvidence, error) {
	evidence := &protocol.FileEvidence{ChangeID: spec.ChangeID, State: "not_applied", BeforeSHA256: spec.BeforeSHA256}
	if _, err := protocol.FileScript(spec); err != nil {
		return evidence, err
	}

	var commitSent atomic.Bool
	var commitResponse error
	var temp string
	verify := func() error {
		var current FileSnapshot
		var metadata *protocol.FileMetadata
		var err error
		if spec.UploadID != "" {
			current, metadata, err = c.UploadSnapshot(ctx, spec.Path, "checking_target", progress)
		} else {
			current, metadata, err = c.ReadEditableFile(ctx, spec.Path)
		}
		if err != nil {
			return err
		}
		if current.SHA256 != spec.BeforeSHA256 || current.Exists != (spec.BeforeSHA256 != "") || current.Exists && (!sameMetadata(metadata, spec.Metadata) || current.Mode != spec.Mode) {
			return protocol.Fail("FILE_CONFLICT", "提交前完整哈希或元数据复核不一致")
		}
		return nil
	}
	if err := verify(); err != nil {
		return evidence, err
	}
	var resolved string
	err := c.WithOrdinarySFTP(ctx, spec.UploadID != "", func(f *sftp.Client) error {
		var err error
		resolved, err = c.checkedReadPath(f, spec.Path)
		if err != nil {
			return err
		}
		if !spec.Delete {
			ext := "hardlink@openssh.com"
			if spec.BeforeSHA256 != "" {
				ext = "posix-rename@openssh.com"
			}
			if _, ok := f.HasExtension(ext); !ok {
				return protocol.Fail("CAPABILITY_UNSUPPORTED", "安全配置提交需要 "+ext+"，服务端未提供")
			}
			temp = path.Join(path.Dir(resolved), ".wingsh-config-"+protocol.ID("tmp"))
			file, err := f.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
			if err != nil {
				return err
			}
			defer file.Close()
			// OpenFile has no creation-mode argument. Only an empty inode exists
			// until chmod and inherited-metadata checks establish safe access.
			if err = file.Chmod(0600); err != nil {
				return err
			}
			// Reject inherited access ACLs before writing candidate plaintext.
			initial, _, err := c.probeFileMetadata(ctx, temp, false, true)
			if err != nil {
				return err
			}
			if initial.Mode != 0600 {
				return protocol.Fail("PERMISSION_DENIED", "临时文件权限无法收敛为 0600")
			}
			checksum := sha256.New()
			writer := &uploadProgressWriter{dst: file, phase: "uploading", total: spec.Size, progress: progress}
			n, err := io.CopyBuffer(writer, io.TeeReader(io.LimitReader(source, spec.Size+1), checksum), make([]byte, protocol.UploadChunkBytes))
			if err != nil {
				return err
			}
			if n != spec.Size {
				return protocol.Fail("FILE_CONFLICT", "上传字节数与冻结的文件大小不一致")
			}
			if hex.EncodeToString(checksum.Sum(nil)) != spec.AfterSHA256 {
				return protocol.Fail("FILE_CONFLICT", "上传内容 SHA-256 与冻结的校验值不一致")
			}
			if _, ok := f.HasExtension("fsync@openssh.com"); ok {
				if err = file.Sync(); err != nil {
					return err
				}
			}
			if spec.Metadata != nil {
				if err = file.Chown(int(spec.Metadata.UID), int(spec.Metadata.GID)); err != nil {
					return err
				}
			}
			if err = file.Chmod(os.FileMode(spec.Mode)); err != nil {
				return err
			}
			if err = file.Close(); err != nil {
				return err
			}
		}
		return nil
	})
	// Do not hold an ordinary SFTP slot while opening another one: hosts with
	// a two-channel budget must be able to edit configurations as well.
	if err == nil && temp != "" {
		if spec.Metadata != nil {
			input := []byte("copy\x00" + spec.Path + "\x00" + temp + "\x00" + spec.Metadata.Attributes)
			if access, ok := fileAccess(ctx); ok {
				_, err = access.Probe(ctx, input, 8192)
			} else {
				_, err = c.controlInput(ctx, metadataProbeCommand, input, 8192)
			}
		}
		var metadata *protocol.FileMetadata
		var hash string
		if err == nil {
			if spec.UploadID != "" {
				var snapshot FileSnapshot
				snapshot, metadata, err = c.UploadSnapshot(ctx, temp, "verifying", progress)
				hash = snapshot.SHA256
			} else {
				metadata, hash, err = c.safeMetadata(ctx, temp)
			}
		}
		if err == nil && (hash != spec.AfterSHA256 || metadata.Mode != spec.Mode || spec.Metadata != nil && !sameMetadata(metadata, spec.Metadata)) {
			err = protocol.Fail("FILE_CONFLICT", "临时文件的内容或元数据无法保真")
		}
	}
	// Keep the final read and dispatch together, including unlinking the
	// staging name after a hard-link creation (metadata requires nlink == 1).
	if err == nil {
		var unlock func()
		unlock, err = lockFileCommit(ctx, c.Host.ID, resolved)
		if err == nil {
			defer unlock()
			err = verify()
		}
	}
	if err == nil && progress != nil {
		err = progress("committing", spec.Size, spec.Size)
	}
	if err == nil {
		err = c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
			checked, err := c.checkedReadPath(f, spec.Path)
			if err != nil {
				return err
			}
			if checked != resolved {
				return protocol.Fail("FILE_CONFLICT", "提交期间父目录已变化")
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			err = authorize(func() error {
				if e := ctx.Err(); e != nil {
					return e
				}
				commitSent.Store(true)
				switch {
				case spec.Delete:
					commitResponse = f.Remove(resolved)
				case spec.BeforeSHA256 == "":
					commitResponse = f.Link(temp, resolved)
				default:
					commitResponse = f.PosixRename(temp, resolved)
				}
				return commitResponse
			})
			if err != nil {
				return err
			}
			evidence.State = "applied"
			evidence.AfterSHA256 = spec.AfterSHA256
			return nil
		})
	}
	var response *sftp.StatusError
	confirmedFailure := commitResponse != nil && errors.As(commitResponse, &response) && response.Code != 6 && response.Code != 7
	if evidence.State == "applied" {
		// The server acknowledged the commit. Cancellation during session teardown
		// cannot revoke that confirmation.
		err = nil
	} else if confirmedFailure {
		err = commitResponse
	} else if commitSent.Load() && (ctx.Err() != nil || err != nil) {
		evidence.State = "unknown"
		evidence.Message = "提交请求已发出，远端结果未知；请人工核验当前文件哈希，勿重试覆盖"
		err = protocol.Fail("REMOTE_STATE_UNKNOWN", evidence.Message)
	}
	if temp != "" {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		cleanupErr := c.WithOrdinarySFTP(cleanupCtx, false, func(f *sftp.Client) error {
			e := f.Remove(temp)
			if isMissing(e) || os.IsNotExist(e) {
				return nil
			}
			return e
		})
		cancel()
		if cleanupErr != nil {
			evidence.Message = strings.TrimSpace(evidence.Message + " 临时文件清理未确认")
		}
	}
	return evidence, err
}
