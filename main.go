// vmctl: create one Proxmox VM from a YAML declaration and a qcow2 image.
// Runs as root on the PVE node. Stateless; fails loudly; never decides for you.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const usage = `vmctl - create a Proxmox VM from a declaration and an image

usage:
  vmctl create <file.yaml> [--key value ...] [--images DIR]

Every top-level key in the file is also a flag (--name web-01 --ip 10.0.0.21/24).
Flags override the file. A value of ? in the file must be given as a flag.
ssh_keys takes a comma separated list of public key file paths.

environment:
  VMCTL_IMAGES   image repository root (same as --images)

keys: ` + "name vmid image storage cores memory disk bridge ip gw user start ssh_keys" + `
file-only: extra (raw passthrough to qm create)
`

func main() {
	if err := runMain(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "vmctl:", err)
		os.Exit(1)
	}
}

func runMain(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	case "create":
		return doCreate(args[1:])
	default:
		return fmt.Errorf("unknown command %q (only \"create\" exists)", args[0])
	}
}

// parseArgs splits args into the declaration file and --key value flags.
func parseArgs(args []string) (file string, flags map[string]string, err error) {
	valid := map[string]bool{"images": true}
	for _, k := range flagKeys() {
		valid[k] = true
	}
	flags = map[string]string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			if file != "" {
				return "", nil, fmt.Errorf("unexpected argument %q (one file only)", a)
			}
			file = a
			continue
		}
		key, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if !valid[key] {
			return "", nil, fmt.Errorf("unknown flag --%s", key)
		}
		if !hasVal {
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("flag --%s needs a value", key)
			}
			i++
			val = args[i]
		}
		if _, dup := flags[key]; dup {
			return "", nil, fmt.Errorf("flag --%s given twice", key)
		}
		flags[key] = val
	}
	if file == "" {
		return "", nil, fmt.Errorf("no declaration file given\n\n%s", usage)
	}
	return file, flags, nil
}

func doCreate(args []string) error {
	file, flags, err := parseArgs(args)
	if err != nil {
		return err
	}
	images := flags["images"]
	delete(flags, "images")
	if images == "" {
		images = os.Getenv("VMCTL_IMAGES")
	}
	if images == "" {
		return fmt.Errorf("image repository not set: use --images DIR or VMCTL_IMAGES")
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	spec, err := parseSpec(data, flags)
	if err != nil {
		return err
	}
	for _, bin := range []string{"qm", "pvesh"} {
		if _, err := exec.LookPath(bin); err != nil {
			return fmt.Errorf("%s not found: vmctl must run on a Proxmox node", bin)
		}
	}

	vmid := spec.VMID
	if spec.AutoVMID {
		if vmid, err = nextID(); err != nil {
			return err
		}
	}
	if err := checkFree(spec.Name, vmid); err != nil {
		return err
	}

	img, err := resolveImage(images, spec.Image)
	if err != nil {
		return err
	}

	keysFile, cleanup, err := writeSSHKeys(spec.SSHKeys)
	if err != nil {
		return err
	}
	err = run("qm", buildCreateArgs(spec, vmid, img.Path, keysFile)...)
	cleanup()
	if err != nil {
		return err
	}

	if spec.Disk != "" {
		if err := run("qm", "resize", fmt.Sprint(vmid), "scsi0", spec.Disk); err != nil {
			return err
		}
	}
	if spec.Start {
		if err := run("qm", "start", fmt.Sprint(vmid)); err != nil {
			return err
		}
	}
	fmt.Printf("vmid %d (%s) created from %s@%s\n", vmid, spec.Name, img.Name, img.Version)
	return nil
}
