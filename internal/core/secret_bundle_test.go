package core

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"runtime"
	"testing"

	"wingsh/internal/credential"
	"wingsh/internal/hostbundle"
	"wingsh/internal/protocol"
)

func secretBundleDevice(t *testing.T) (*Core, string) {
	t.Helper()
	c := bundleDestination(t)
	key := make([]byte, 32)
	rand.Read(key)
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return credential.Cipher(key) }
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "迁移项目"})
	if err != nil {
		t.Fatal(err)
	}
	return c, w.ID
}

func TestSecretBundleMigration(t *testing.T) {
	source, workspace := secretBundleDevice(t)
	target, dest := secretBundleDevice(t)
	password := protocol.ID("password")
	text := "  " + protocol.ID("canary") + "\n"
	binary := make([]byte, 257)
	rand.Read(binary)
	binary[0] = 0
	binary[1] = 255
	for _, d := range []SecretDecision{
		{ID: workspace, Action: "create", Key: "TOKEN", Type: "text", Environment: "prod", Purpose: "secret purpose", Values: map[string]string{"TOKEN": text}},
		{ID: workspace, Action: "create", Key: "CERT", Type: "file", Environment: "prod", Purpose: "证书"},
		{ID: workspace, Action: "create", Key: "UNSELECTED", Type: "text", Environment: "prod", Purpose: "local only", Values: map[string]string{"UNSELECTED": protocol.ID("skip")}},
	} {
		var files map[string][]byte
		if d.Type == "file" {
			files = map[string][]byte{"CERT": binary}
		}
		if err := source.DecideProjectSecrets(d, files); err != nil {
			t.Fatal(err)
		}
	}
	var refs []SecretBundleSelection
	for _, e := range source.secretOverview().Entries[:2] {
		refs = append(refs, SecretBundleSelection{e.Key, e.ID, e.Version})
	}
	for _, test := range []struct {
		env, pass string
		selection []SecretBundleSelection
	}{
		{"prod", "short", refs}, {"wrong", password, refs}, {"prod", password, []SecretBundleSelection{refs[0], refs[0]}},
	} {
		if b, err := source.ExportSecretBundle(workspace, test.env, test.selection, test.pass); err == nil || len(b) > 0 {
			t.Fatal("invalid export succeeded")
		}
	}
	sealed, err := source.ExportSecretBundle(workspace, "prod", refs, password)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(sealed, []byte("WINGSHS1")) {
		t.Fatal("unexpected secret format")
	}
	for _, v := range []string{"迁移项目", "secret purpose", "TOKEN", text, base64.StdEncoding.EncodeToString(binary), password} {
		if bytes.Contains(sealed, []byte(v)) {
			t.Fatal("plaintext in encrypted export")
		}
	}
	path := writeBundle(t, sealed)
	if _, err = target.PreviewHostBundle(path, password); err == nil {
		t.Fatal("accepted secret bundle as host file")
	}
	if _, err = target.PreviewSecretBundle(path, password+"x"); err == nil {
		t.Fatal("accepted wrong password")
	}
	preview, err := target.PreviewSecretBundle(path, password)
	if err != nil || len(preview.Items) != 2 || preview.Workspace != "迁移项目" || preview.Environment != "prod" {
		t.Fatal("bad preview", err)
	}
	public, err := json.Marshal(preview)
	if err != nil || bytes.Contains(public, []byte("canary")) || bytes.Contains(public, []byte("value")) || bytes.Contains(public, []byte("UNSELECTED")) || bytes.Contains(public, []byte(base64.StdEncoding.EncodeToString(binary))) {
		t.Fatal("preview disclosed value or unselected entry")
	}
	if target.secrets.account != "" {
		t.Fatal("preview modified device")
	}
	create := []SecretBundleSelection{{Key: "TOKEN"}, {Key: "CERT"}}
	importTo := func(env string, selection []SecretBundleSelection) (int, error) {
		return target.ImportSecretBundle(path, password, preview.Digest, dest, env, selection)
	}
	if n, err := importTo("staging", create[:1]); err != nil || n != 1 {
		t.Fatal("partial selection", err)
	}
	if n, err := importTo("staging", []SecretBundleSelection{create[1], create[0]}); err == nil || n != 0 || len(target.secretOverview().Entries) != 1 {
		t.Fatal("implicit overwrite or partial commit")
	}
	if n, err := importTo("production", create); err != nil || n != 2 {
		t.Fatal("batch import", err)
	}
	if err = target.loadSecrets(); err != nil || target.secrets.locked() {
		t.Fatal("reopen failed", err)
	}
	a, err := target.secrets.cipher()
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string][]byte{"TOKEN": []byte(text), "CERT": binary} {
		e := target.secrets.catalog.find(dest, "production", k)
		if e == nil || len(e.Grants) != 0 || len(e.Previous) != 0 {
			t.Fatal("expected new unbound secret")
		}
		got, err := e.open(a)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("bytes changed during migration")
		}
		if _, err := source.secrets.catalog.find(workspace, "prod", k).open(a); err == nil {
			t.Fatal("source value opened with destination key")
		}
	}
	sealed[len(sealed)-1] ^= 1
	if err = os.WriteFile(path, sealed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = target.PreviewSecretBundle(path, password); err == nil {
		t.Fatal("accepted tampering")
	}
	if _, err = importTo("another", create); err == nil || asError(err).Code != "FILE_CONFLICT" {
		t.Fatal("ignored change after preview")
	}
}

func TestSecretBundleOverwriteRevokes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	h, token, p := secretFixture(t, "auto")
	c := h.core
	old, _ := provisionTestSecrets(t, c, token, p)
	e := c.secretOverview().Entries[0]
	next := protocol.ID("new")
	password := protocol.ID("pass")
	if err := c.DecideProjectSecrets(SecretDecision{Action: "replace", ID: e.ID, Version: e.Version, Values: map[string]string{e.Key: next}}, nil); err != nil {
		t.Fatal(err)
	}
	e = c.secretOverview().Entries[0]
	refs := []SecretBundleSelection{{e.Key, e.ID, e.Version}}
	sealed, err := c.ExportSecretBundle(e.Workspace, e.Environment, refs, password)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := hostbundle.OpenSecrets(sealed, password)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	for _, v := range []string{base64.StdEncoding.EncodeToString([]byte(old)), p.HostID, p.Items[0].Target.Path, c.secrets.account, e.ID, "Grants", "Previous"} {
		if bytes.Contains(plain, []byte(v)) {
			t.Fatal("bundle contained history or authorization")
		}
	}
	path := writeBundle(t, sealed)
	preview, err := c.PreviewSecretBundle(path, password)
	if err != nil {
		t.Fatal(err)
	}
	apply := func() (int, error) {
		return c.ImportSecretBundle(path, password, preview.Digest, e.Workspace, e.Environment, refs)
	}
	if n, err := apply(); err != nil || n != 1 {
		t.Fatal("confirmed overwrite failed", err)
	}
	if _, err := apply(); err == nil {
		t.Fatal("stale overwrite confirmation accepted")
	}
	if err = c.loadSecrets(); err != nil {
		t.Fatal(err)
	}
	current := c.secretOverview().Entries[0]
	if len(current.Locations) != 0 || current.Version != e.Version+1 || c.secrets.filter(p.HostID).Mask(old) == old {
		t.Fatal("overwrite retained grant or lost protection")
	}
	if r := accessRPC(c, token, "secrets.request", p); !r.OK || r.Data.(protocol.SecretStatus).State != "revoked" {
		t.Fatal("prior request still approved", r.Error)
	}
	for _, method := range []string{"secrets.export", "secrets.import", "secrets.preview"} {
		if r := accessRPC(c, token, method, map[string]any{}); r.OK || r.Error.Code != "CAPABILITY_UNSUPPORTED" {
			t.Fatal("unexpected AI transfer capability", method, r.Error)
		}
	}
}

func TestSecretBundleRejectsInvalidContents(t *testing.T) {
	c, _ := secretBundleDevice(t)
	password := protocol.ID("password")
	header := `{"workspace":"test","environment":"prod"}` + "\n"
	line := `{"key":"KEY","type":"text","purpose":"sample","value":"YQ=="}` + "\n"
	for _, payload := range []string{header, header + line + line, header + `{"key":"KEY","type":"text","purpose":"sample","value":"YQ==","grants":[]}` + "\n", header + line + "garbage"} {
		sealed, err := hostbundle.SealSecrets([]byte(payload), password)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.PreviewSecretBundle(writeBundle(t, sealed), password); err == nil {
			t.Fatal("invalid bundle accepted")
		}
	}
	hosts, err := hostbundle.Seal([]byte(header+line), password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.PreviewSecretBundle(writeBundle(t, hosts), password); err == nil {
		t.Fatal("accepted host file")
	}
	copy(hosts, []byte("WINGSHS1"))
	if _, err = c.PreviewSecretBundle(writeBundle(t, hosts), password); err == nil {
		t.Fatal("file type was not authenticated")
	}
}
