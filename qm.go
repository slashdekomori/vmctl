package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// opt is one `--key value` pair for qm create.
type opt struct{ k, v string }

// buildCreateArgs returns the argument list for `qm create`.
// Options from spec.Extra replace tool-generated ones with the same name,
// and are appended otherwise.
func buildCreateArgs(s *Spec, vmid int, imagePath, sshKeysFile string) []string {
	opts := []opt{{"name", s.Name}}
	if s.Cores != "" {
		opts = append(opts, opt{"cores", s.Cores})
	}
	if s.Memory != "" {
		opts = append(opts, opt{"memory", s.Memory})
	}
	opts = append(opts,
		opt{"net0", "virtio,bridge=" + s.Bridge},
		opt{"scsi0", fmt.Sprintf("%s:0,import-from=%s", s.Storage, imagePath)},
		opt{"ide2", s.Storage + ":cloudinit"},
		opt{"boot", "order=scsi0"},
	)
	if s.IP != "" {
		ipc := "ip=" + s.IP
		if s.GW != "" {
			ipc += ",gw=" + s.GW
		}
		opts = append(opts, opt{"ipconfig0", ipc})
	}
	if s.User != "" {
		opts = append(opts, opt{"ciuser", s.User})
	}
	if sshKeysFile != "" {
		opts = append(opts, opt{"sshkeys", sshKeysFile})
	}

	extraKeys := make([]string, 0, len(s.Extra))
	for k := range s.Extra {
		extraKeys = append(extraKeys, k)
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		replaced := false
		for i := range opts {
			if opts[i].k == k {
				opts[i].v = s.Extra[k]
				replaced = true
			}
		}
		if !replaced {
			opts = append(opts, opt{k, s.Extra[k]})
		}
	}

	args := []string{"create", strconv.Itoa(vmid)}
	for _, o := range opts {
		args = append(args, "--"+o.k, o.v)
	}
	return args
}

// findConflict inspects `pvesh get /cluster/resources --type vm` JSON output.
func findConflict(resourcesJSON []byte, name string, vmid int) error {
	var res []struct {
		VMID int    `json:"vmid"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(resourcesJSON, &res); err != nil {
		return fmt.Errorf("parse cluster resources: %w", err)
	}
	for _, r := range res {
		if r.VMID == vmid {
			return fmt.Errorf("vmid %d is already used by %q", vmid, r.Name)
		}
		if r.Name == name {
			return fmt.Errorf("name %q is already used by vmid %d", name, r.VMID)
		}
	}
	return nil
}

func parseNextID(out []byte) (int, error) {
	s := strings.Trim(strings.TrimSpace(string(out)), `"`)
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("unexpected nextid output %q", s)
	}
	return n, nil
}

// run executes a command with no shell, streaming its output. The command
// line is echoed to stderr so you can see exactly what ran.
func run(name string, args ...string) error {
	fmt.Fprintln(os.Stderr, "+", displayCmd(name, args))
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s failed: %w", name, args[0], err)
	}
	return nil
}

// output runs a command and returns its stdout; stderr is passed through.
func output(name string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stdout = &out
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s %s failed: %w", name, strings.Join(args, " "), err)
	}
	return out.Bytes(), nil
}

// displayCmd quotes arguments for printing only; execution never uses a shell.
func displayCmd(name string, args []string) string {
	parts := []string{name}
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n'\"$&;|<>()*?[]{}\\`!#~") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, " ")
}

func nextID() (int, error) {
	out, err := output("pvesh", "get", "/cluster/nextid")
	if err != nil {
		return 0, err
	}
	return parseNextID(out)
}

func checkFree(name string, vmid int) error {
	out, err := output("pvesh", "get", "/cluster/resources", "--type", "vm", "--output-format", "json")
	if err != nil {
		return err
	}
	return findConflict(out, name, vmid)
}

// writeSSHKeys concatenates the key files into one 0600 temp file, which is
// what `qm create --sshkeys` reads. cleanup removes it.
func writeSSHKeys(paths []string) (file string, cleanup func(), err error) {
	noop := func() {}
	if len(paths) == 0 {
		return "", noop, nil
	}
	var b strings.Builder
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return "", noop, fmt.Errorf("ssh key file: %w", err)
		}
		k := strings.TrimSpace(string(data))
		if k == "" {
			return "", noop, fmt.Errorf("ssh key file %s is empty", p)
		}
		b.WriteString(k + "\n")
	}
	f, err := os.CreateTemp("", "vmctl-sshkeys-*")
	if err != nil {
		return "", noop, err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", noop, err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", noop, err
	}
	return f.Name(), func() { os.Remove(f.Name()) }, nil
}
