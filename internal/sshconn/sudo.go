package sshconn

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"wingsh/internal/protocol"
)

// The only program started by sudo before receiving the frozen payload. It
// consumes transport input, verifies it, then replaces stdin with /dev/null.
// An unlinked, open script inode survives exec without any replaceable pathname.
const SudoHelper = `import os,sys,json,hashlib,tempfile,subprocess,base64,shutil
sys.stderr.write(sys.argv[1]);sys.stderr.flush()
length=sys.stdin.buffer.readline(16)
if not length.endswith(b'\n') or not length[:-1].isdigit(): raise SystemExit("Invalid WingSH payload length")
length=int(length)
if length>26*1024*1024: raise SystemExit("WingSH payload too large")
raw=sys.stdin.buffer.read(length)
if len(raw)!=length or hashlib.sha256(raw).hexdigest()!=sys.argv[2]:
 raise SystemExit("WingSH sudo payload mismatch")
p=json.loads(raw)
if p.get("file_channel"):
 paths=["/usr/lib/openssh/sftp-server","/usr/lib/ssh/sftp-server","/usr/libexec/sftp-server","/usr/libexec/openssh/sftp-server"]
 program=next((x for x in paths if os.path.isfile(x) and os.access(x,os.X_OK)),None)
 if not program: raise SystemExit("SFTP server executable unavailable")
 child=subprocess.Popen([program],stdin=subprocess.PIPE)
 try:
  while True:
   data=sys.stdin.buffer.read1(65536)
   if not data: break
   child.stdin.write(data);child.stdin.flush()
 except BrokenPipeError: pass
 finally: child.stdin.close()
 raise SystemExit(child.wait())
fd=os.open(os.devnull,os.O_RDONLY)
os.dup2(fd,0);os.close(fd)
if p.get("cwd"): os.chdir(p["cwd"])
env=os.environ.copy();env.update(p.get("env") or {})
argv=p.get("argv")
if not argv:
 fd,name=tempfile.mkstemp(prefix=".wingsh-script-")
 try:
  os.unlink(name)
  with os.fdopen(os.dup(fd),"wb") as f: f.write(p["script"].encode("utf-8"))
  os.lseek(fd,0,os.SEEK_SET);os.set_inheritable(fd,True)
  interpreter=sys.executable if p["interpreter"]=="/usr/bin/python3" else p["interpreter"]
  argv=[interpreter,"/dev/fd/"+str(fd)]
  if interpreter.endswith('python3'):
   # Python may reopen /dev/fd while detecting source encoding. Read the
   # approved inode once in a fixed bootstrap without sharing its seek offset.
   bootstrap="import os,sys; f=int(sys.argv[1]); source=os.fdopen(os.dup(f),'rb').read(); os.lseek(f,0,0); name='/dev/fd/'+str(f); sys.argv=[name]; exec(compile(source,name,'exec'),{'__name__':'__main__','__file__':name})"
   argv=[interpreter,'-I','-c',bootstrap,str(fd)]
 except BaseException:
  os.close(fd);raise
if p.get("stdin"):
 inputs=base64.b64decode(p["stdin"],validate=True)
 inherited=(fd,) if p.get("script") else ()
 result=subprocess.run(argv,input=inputs,env=env,pass_fds=inherited)
 raise SystemExit(result.returncode)
os.execve(argv[0],argv,env)
`

func SudoCommand(spec protocol.SudoExecution, prompt, ready string) (string, []byte, error) {
	if err := spec.Validate(); err != nil {
		return "", nil, err
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return "", nil, err
	}
	return sudoCommand(spec.User, prompt, ready, data), frameSudoPayload(data), nil
}

func frameSudoPayload(data []byte) []byte {
	return append([]byte(fmt.Sprintf("%d\n", len(data))), data...)
}

func sudoCommand(user, prompt, ready string, data []byte) string {
	quote := func(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\\''") + "'" }
	return "/usr/bin/sudo -k -S -p " + quote(prompt) + " -u " + quote(user) + " -- /usr/bin/python3 -I -c " + quote(SudoHelper) + " " + quote(ready) + fmt.Sprintf(" %x", sha256.Sum256(data))
}

func SudoFileChannel(user, prompt, ready string) (string, []byte, error) {
	probe := protocol.SudoExecution{User: user, Argv: []string{"/bin/true"}}
	if err := probe.Validate(); err != nil {
		return "", nil, err
	}
	data := []byte(`{"file_channel":true}`)
	return sudoCommand(probe.User, prompt, ready, data), frameSudoPayload(data), nil
}
