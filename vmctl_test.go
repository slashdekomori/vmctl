package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const baseYAML = `
name: ?
vmid: auto
image: debian-13-wired
storage: local-lvm
cores: 2
memory: 2048
disk: 20G
bridge: vmbr0
ip: ?
gw: 10.0.0.1
user: debian
ssh_keys: [/root/.ssh/id_ed25519.pub]
start: true
extra:
  agent: 1
  cpu: host
`

func TestPlaceholderMustBeFilled(t *testing.T) {
	_, err := parseSpec([]byte(baseYAML), nil)
	if err == nil {
		t.Fatal("expected error for unfilled ? values")
	}
	for _, want := range []string{"--name", "--ip"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestFlagsFillAndOverride(t *testing.T) {
	s, err := parseSpec([]byte(baseYAML), map[string]string{
		"name": "web-01", "ip": "10.0.0.21/24", "cores": "4",
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "web-01" || s.IP != "10.0.0.21/24" || s.Cores != "4" || !s.AutoVMID {
		t.Fatalf("unexpected spec: %+v", s)
	}
	if !s.Start || s.Extra["cpu"] != "host" || s.Extra["agent"] != "1" {
		t.Fatalf("unexpected spec: %+v", s)
	}
}

func TestVMIDPlaceholder(t *testing.T) {
	y := strings.Replace(baseYAML, "vmid: auto", "vmid: ?", 1)
	fl := map[string]string{"name": "a", "ip": "dhcp"}
	if _, err := parseSpec([]byte(y), fl); err == nil || !strings.Contains(err.Error(), "--vmid") {
		t.Fatalf("expected unfilled vmid, got %v", err)
	}
	fl["vmid"] = "121"
	fl["gw"] = "" // gw invalid with dhcp: covered separately
	delete(fl, "gw")
	s, err := parseSpec([]byte(strings.Replace(y, "gw: 10.0.0.1\n", "", 1)), fl)
	if err != nil || s.VMID != 121 || s.AutoVMID {
		t.Fatalf("got %+v, %v", s, err)
	}
}

func TestUnknownKeys(t *testing.T) {
	if _, err := parseSpec([]byte("name: a\nbogus: 1\n"), nil); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("expected unknown key error, got %v", err)
	}
}

func TestValidation(t *testing.T) {
	ok := map[string]string{"name": "a", "ip": "10.0.0.5/24"}
	cases := map[string]map[string]string{
		"vmid":  {"vmid": "7"},
		"ip":    {"ip": "10.0.0.5"},
		"image": {"image": "../etc"},
		"start": {"start": "maybe"},
		"gw":    {"gw": "nope"},
	}
	for want, override := range cases {
		fl := map[string]string{}
		for k, v := range ok {
			fl[k] = v
		}
		for k, v := range override {
			fl[k] = v
		}
		_, err := parseSpec([]byte(baseYAML), fl)
		if err == nil || !strings.Contains(err.Error(), want+":") {
			t.Errorf("%s: expected error, got %v", want, err)
		}
	}
	// gw without static ip
	_, err := parseSpec([]byte(baseYAML), map[string]string{"name": "a", "ip": "dhcp"})
	if err == nil || !strings.Contains(err.Error(), "gw:") {
		t.Errorf("expected gw/dhcp error, got %v", err)
	}
}

func TestRequiredKeys(t *testing.T) {
	_, err := parseSpec([]byte("name: a\n"), nil)
	if err == nil {
		t.Fatal("expected missing required keys")
	}
	for _, k := range []string{"vmid", "image", "storage", "bridge"} {
		if !strings.Contains(err.Error(), "missing required key: "+k) {
			t.Errorf("missing mention of %s: %v", k, err)
		}
	}
}

func TestSSHKeysFlag(t *testing.T) {
	s, err := parseSpec([]byte(baseYAML), map[string]string{
		"name": "a", "ip": "10.0.0.5/24", "ssh_keys": "/a.pub, /b.pub",
	})
	if err != nil || !reflect.DeepEqual(s.SSHKeys, []string{"/a.pub", "/b.pub"}) {
		t.Fatalf("got %+v, %v", s, err)
	}
}

func TestBuildCreateArgs(t *testing.T) {
	s, err := parseSpec([]byte(baseYAML), map[string]string{"name": "web-01", "ip": "10.0.0.21/24"})
	if err != nil {
		t.Fatal(err)
	}
	s.Extra["net0"] = "virtio,bridge=vmbr0,tag=10" // extra replaces generated option
	got := strings.Join(buildCreateArgs(s, 121, "/mnt/images/x/1/x-1.qcow2", "/tmp/keys"), " ")
	for _, want := range []string{
		"create 121", "--name web-01", "--cores 2", "--memory 2048",
		"--net0 virtio,bridge=vmbr0,tag=10",
		"--scsi0 local-lvm:0,import-from=/mnt/images/x/1/x-1.qcow2",
		"--ide2 local-lvm:cloudinit", "--boot order=scsi0",
		"--ipconfig0 ip=10.0.0.21/24,gw=10.0.0.1",
		"--ciuser debian", "--sshkeys /tmp/keys", "--agent 1", "--cpu host",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("args missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "--net0") != 1 {
		t.Errorf("net0 duplicated: %s", got)
	}
}

func TestFindConflict(t *testing.T) {
	js := []byte(`[{"vmid":100,"name":"db"},{"vmid":101,"name":"web-01"},{"vmid":102}]`)
	if err := findConflict(js, "new", 103); err != nil {
		t.Errorf("unexpected: %v", err)
	}
	if err := findConflict(js, "new", 100); err == nil {
		t.Error("expected vmid conflict")
	}
	if err := findConflict(js, "web-01", 120); err == nil {
		t.Error("expected name conflict")
	}
}

func TestParseNextID(t *testing.T) {
	for in, want := range map[string]int{"100\n": 100, "\"123\"\n": 123} {
		if n, err := parseNextID([]byte(in)); err != nil || n != want {
			t.Errorf("%q: got %d, %v", in, n, err)
		}
	}
	if _, err := parseNextID([]byte("nope")); err == nil {
		t.Error("expected error")
	}
}

func mkImage(t *testing.T, root, name, ver string) {
	t.Helper()
	d := filepath.Join(root, name, ver)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"SHA256SUMS", "manifest.json", name + "-" + ver + ".qcow2"} {
		if err := os.WriteFile(filepath.Join(d, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResolveImage(t *testing.T) {
	root := t.TempDir()
	mkImage(t, root, "deb", "20261120.9")
	mkImage(t, root, "deb", "20261120.12")
	if err := os.Symlink("20261120.12", filepath.Join(root, "deb", "latest")); err != nil {
		t.Fatal(err)
	}

	img, err := resolveImage(root, "deb")
	if err != nil || img.Version != "20261120.12" || !strings.HasSuffix(img.Path, "deb-20261120.12.qcow2") {
		t.Fatalf("latest: %+v, %v", img, err)
	}
	img, err = resolveImage(root, "deb@20261120.9")
	if err != nil || img.Version != "20261120.9" {
		t.Fatalf("pinned: %+v, %v", img, err)
	}
	if _, err := resolveImage(root, "deb@nope"); err == nil {
		t.Error("expected error for missing version")
	}
	if _, err := resolveImage(root, "missing"); err == nil {
		t.Error("expected error for missing image")
	}
	// two qcow2 files in one dir is ambiguous
	os.WriteFile(filepath.Join(root, "deb", "20261120.9", "extra.qcow2"), []byte("x"), 0o644)
	if _, err := resolveImage(root, "deb@20261120.9"); err == nil {
		t.Error("expected error for ambiguous image dir")
	}
}

func TestParseArgs(t *testing.T) {
	f, fl, err := parseArgs([]string{"a.yaml", "--name", "x", "--ip=1.2.3.4/24", "--images", "/i"})
	if err != nil || f != "a.yaml" || fl["name"] != "x" || fl["ip"] != "1.2.3.4/24" || fl["images"] != "/i" {
		t.Fatalf("%v %v %v", f, fl, err)
	}
	for _, bad := range [][]string{
		{"a.yaml", "--nope", "1"}, {"a.yaml", "--name"}, {"a", "b"},
		{"a.yaml", "--name", "x", "--name", "y"}, {"--name", "x"},
	} {
		if _, _, err := parseArgs(bad); err == nil {
			t.Errorf("expected error for %v", bad)
		}
	}
}

func TestWriteSSHKeys(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.pub"), filepath.Join(d, "b.pub")
	os.WriteFile(a, []byte("ssh-ed25519 AAA a@x\n"), 0o644)
	os.WriteFile(b, []byte("ssh-rsa BBB b@x"), 0o644)
	f, cleanup, err := writeSSHKeys([]string{a, b})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(f)
	if string(data) != "ssh-ed25519 AAA a@x\nssh-rsa BBB b@x\n" {
		t.Errorf("unexpected content %q", data)
	}
	cleanup()
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Error("temp file not removed")
	}
	if _, _, err := writeSSHKeys([]string{filepath.Join(d, "missing")}); err == nil {
		t.Error("expected error for missing key file")
	}
}
