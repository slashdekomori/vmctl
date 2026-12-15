# vmctl: plan and reference

A single Go binary that runs **as root on a Proxmox node** and turns one YAML
declaration plus a qcow2 image from your NFS image repository into a running VM.

It has no state file, no ssh, no API client, and no opinions about what already
exists. If something is wrong it stops and shows you the raw error.

## Status

| Part | State |
|---|---|
| Spec parsing, validation, flags, `?` placeholders | done, unit-tested |
| Image resolution (`latest`, `name@version`) | done, unit-tested |
| `qm create` argument building, conflict check, vmid auto | done, unit-tested |
| Whole flow against fake `qm`/`pvesh` | smoke-tested |
| **Against a real Proxmox node** | **not yet run, see "Verify on first run"** |

## Why this shape

- **Templates are the thing being removed.** A VM is created straight from the
  image with `import-from`, so there is no template to build or keep in sync.
- **Stateless on purpose.** The Proxmox cluster is the only source of truth.
  Restructure your files however you like; nothing can drift or become
  incompatible, because the tool remembers nothing.
- **Not smart on purpose.** No plan, diff, recreate, rollback or retries. A
  half-created VM stays for you to look at and `qm destroy`.
- **Runs on the node.** Calls `qm`/`pvesh` directly (no shell), so there is no
  quoting problem, no token handling, and no copy of data on another machine.
  A remote mode is a future wrapper, not part of this tool.

## Command

```
vmctl create <file.yaml> [--key value ...] [--images DIR]
```

That is the whole CLI. Everything else is Proxmox's job:

| You want | Use |
|---|---|
| list VMs | `qm list` |
| stop / remove | `qm stop <id>`, `qm destroy <id>` |
| change a VM | `qm set`, or destroy and create again |

## Declaration reference

One flat file per VM. Every key below is also a flag (`--name web-01`), except
`extra`. Flags override the file. To make a variant, `cp` the file and edit it.

| Key | Required | Meaning |
|---|---|---|
| `name` | yes | VM name. Must not already exist in the cluster. |
| `vmid` | yes | A number (>= 100), `auto` (next free id), or `?` (give `--vmid`). |
| `image` | yes | `debian-13-wired` (= `latest`) or `debian-13-wired@20261208.9`. |
| `storage` | yes | Proxmox storage for the disk and cloud-init drive, e.g. `local-lvm`. |
| `bridge` | yes | Network bridge, e.g. `vmbr0`. Creates `net0` as virtio. |
| `cores`, `memory` | no | Passed through. Omit for Proxmox defaults. |
| `disk` | no | Passed to `qm resize <id> scsi0 <disk>`, e.g. `20G` or `+10G`. |
| `ip` | no | `dhcp` or CIDR (`10.0.0.21/24`). Omit for no `ipconfig0`. |
| `gw` | no | Gateway. Only valid with a static `ip`. |
| `user` | no | Cloud-init user (`--ciuser`). |
| `ssh_keys` | no | List of public key **file paths**. Flag form: comma separated. |
| `start` | no | Start after creation. Default `true`. |
| `extra` | no | Map of raw `qm create` options. File only. |

### Rules

- `?` means "must come from a flag". Every unfilled `?` is listed in one error.
- Unknown keys (file or flags) are errors, so typos never silently drop an option.
- `extra` entries replace a generated option of the same name (for example
  `net0: virtio,bridge=vmbr0,tag=10`), otherwise they are appended.
- No layering or merging, and no prompting. Values come from the file or flags.
- A bare `?` is YAML's "complex key" marker, so vmctl quotes lines whose whole
  value is `?` before parsing. Writing `"?"` yourself works too.

### Example

```yaml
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
ssh_keys:
  - /root/.ssh/id_ed25519.pub
start: true
extra:
  agent: 1
  scsihw: virtio-scsi-single
```

```
export VMCTL_IMAGES=/mnt/images
vmctl create web-01.yaml --name web-01 --ip 10.0.0.21/24
```

## What `create` does

1. Parse the file, apply flags, validate. Stop on any unfilled `?`, unknown key
   or invalid value (all reported together).
2. If `vmid: auto`, ask `pvesh get /cluster/nextid`.
3. Check the name and vmid are free cluster-wide
   (`pvesh get /cluster/resources --type vm`). Stop if either is taken.
4. Resolve the image: `<root>/<name>/<version|latest>`, follow symlinks, require
   exactly one `.qcow2` in the directory. The real version is printed at the end.
5. Write the ssh key files into one temporary 0600 file, run `qm create` with
   `--scsi0 <storage>:0,import-from=<path>`, `--ide2 <storage>:cloudinit`,
   `--boot order=scsi0`, `--net0`, `--ipconfig0`, `--ciuser`, `--sshkeys` and
   `extra`. Delete the temporary file.
6. `qm resize <id> scsi0 <disk>` if `disk` is set.
7. `qm start <id>` if `start` is true.

Each command line is echoed to stderr as it runs (`+ qm create ...`). Any failure
stops immediately with a non-zero exit.

## Image repository contract

```
<root>/<image>/<version>/<anything>.qcow2     (exactly one qcow2 per version dir)
<root>/<image>/<version>/SHA256SUMS            (ignored by vmctl)
<root>/<image>/<version>/manifest.json         (ignored by vmctl, for later)
<root>/<image>/latest -> <version>             (symlink)
```

**vmctl does not verify checksums.** NFS is your own storage, and hashing a large
image over NFS on every create just reads it twice. The trade is that the
*publisher* must guarantee that everything visible is complete:

1. pull into a staging dir on the same filesystem as the repository,
2. `sha256sum -c`,
3. `mv` it to `<image>/<version>` (atomic rename),
4. flip `latest` last (`ln -sfn` + `mv -T`).

`scripts/publish-image.sh` does exactly this and can be called from the runner
after `oras pull`. If an image is corrupt anyway, `qemu-img` inside `import-from`
usually fails loudly.

## Configuration

Only one setting: the image root, via `--images DIR` or `VMCTL_IMAGES`.

## Build and install

```
make test              # vet + unit tests
make build             # dist/vmctl-linux-amd64 (static)
make build-arm64       # if your node is arm
scp dist/vmctl-linux-amd64 root@pve1:/usr/local/bin/vmctl
```

The only dependency (`gopkg.in/yaml.v3`) is vendored, so building needs no
network. Requires Go 1.22+.

## Verify on first run

These are Proxmox behaviours I could not test from here. Try a throwaway VM first:

1. `import-from=<path>` on `--scsi0` needs a recent Proxmox (8.x).
2. `qm create --sshkeys <file>` reading the key from a file path. If your version
   wants the key text instead, the change is one place: `writeSSHKeys` and the
   `sshkeys` option in `buildCreateArgs` (`qm.go`).
3. `qm resize` errors if `disk` is smaller than (or maybe equal to) the image's
   disk. That is the raw Proxmox error by design. Use `+10G` for relative growth.
4. `scsihw` defaults to `lsi` in Proxmox. Put `scsihw: virtio-scsi-single` in
   `extra` if you want virtio-scsi.
5. Serial console for cloud images (`serial0: socket`, `vga: serial0`) is left to
   `extra` on purpose.

## Deliberately not included

- No `plan`, `rm`, `ls`, `--dry-run`, drift detection or state file.
- No checksum verification in the tool (see publisher contract above).
- No remote/ssh mode and no API client. Future: a thin wrapper that ssh-runs this binary.
- No file layering/merging and no interactive prompts.
- No use of `manifest.json` yet. Later it could supply defaults (disk size, OS type).
- No TUI. If wanted later, it should just produce the YAML and call `vmctl create`.

If you catch yourself adding `--force`, `--update` or `--if-missing`, that is the
tool starting to fight you. Decide first whether you really want that.

## Code map

| File | Purpose |
|---|---|
| `main.go` | CLI parsing and the create flow |
| `spec.go` | YAML + flags, placeholders, validation |
| `image.go` | Image reference to qcow2 path |
| `qm.go` | `qm create` arguments, `pvesh` calls, command running, ssh key file |
| `vmctl_test.go` | Unit tests |
| `examples/` | `base.yaml`, `minimal.yaml` |
| `scripts/publish-image.sh` | Optional atomic publisher for the image runner |
| `vendor/` | Vendored yaml.v3 |
