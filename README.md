# vmctl

Create a Proxmox VM on the node from one YAML declaration and a qcow2 image. Stateless: no state file, no ssh, no API client.

## Build

Requires Go 1.22+. `yaml.v3` is vendored, so no network is needed.

```sh
make test          # go vet + unit tests
make build         # dist/vmctl-linux-amd64 (static)
make build-arm64   # dist/vmctl-linux-arm64
scp dist/vmctl-linux-amd64 root@pve1:/usr/local/bin/vmctl
```

## Usage

Runs as root on the Proxmox node. Needs `qm` and `pvesh` on `PATH`.

```sh
export VMCTL_IMAGES=/mnt/images
vmctl create web-01.yaml --name web-01 --ip 10.0.0.21/24
```

```
vmctl create <file.yaml> [--key value ...] [--images DIR]
```

- Every top-level key except `extra` is also a flag; flags override the file.
- `?` in the file means "must be given as a flag". All unfilled `?`, unknown keys and invalid values are reported together.
- `ssh_keys` takes public key **file paths**; flag form is comma separated.
- Image root comes from `--images DIR` or `VMCTL_IMAGES`. Default: none, must be set.

## Declaration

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

| Key | Required | Meaning |
|---|---|---|
| `name` | yes | VM name, must not already exist in the cluster |
| `vmid` | yes | Number >= 100, `auto` (next free id), or `?` |
| `image` | yes | `name` (= `latest`) or `name@version` |
| `storage` | yes | Proxmox storage for disk and cloud-init drive |
| `bridge` | yes | Network bridge; creates `net0` as virtio |
| `cores`, `memory` | no | Passed to `qm create` |
| `disk` | no | Passed to `qm resize <id> scsi0 <disk>`, e.g. `20G` or `+10G` |
| `ip` | no | `dhcp` or CIDR; omit for no `ipconfig0` |
| `gw` | no | Gateway, only with a static `ip` |
| `user` | no | Cloud-init user (`ciuser`) |
| `ssh_keys` | no | List of public key file paths |
| `start` | no | Start after creation, default `true` |
| `extra` | no | Map of raw `qm create` options; file only. Replaces generated options with the same name |

Examples: `examples/base.yaml`, `examples/minimal.yaml`.

## What `create` does

1. Parse and validate the file, apply flags.
2. `vmid: auto` → `pvesh get /cluster/nextid`.
3. Check name and vmid are free via `pvesh get /cluster/resources --type vm`.
4. Resolve `<root>/<image>/<version|latest>` to exactly one `.qcow2`.
5. Write ssh keys to a temporary 0600 file and run `qm create` with `import-from`, cloud-init and `extra`; remove the temp file.
6. `qm resize <id> scsi0 <disk>` if `disk` is set.
7. `qm start <id>` if `start` is true.

Stops on the first error with a non-zero exit.

## Image repository

```
<root>/<image>/<version>/<anything>.qcow2   exactly one per version dir
<root>/<image>/<version>/SHA256SUMS        ignored
<root>/<image>/<version>/manifest.json     ignored
<root>/<image>/latest -> <version>
```

vmctl does **not** verify checksums. Publish atomically on the same filesystem:

```sh
scripts/publish-image.sh <staging_dir> <image_name> <version>
```

It verifies `SHA256SUMS`, renames the staging dir into `<image>/<version>`, then flips `latest`.

## Caveats

- Tested against fake `qm`/`pvesh`; not yet run on a real Proxmox node.
- `import-from=` needs Proxmox 8.x.
- `qm create --sshkeys <file>` passes a file path; if your version wants key text, change `writeSSHKeys` / `buildCreateArgs` in `qm.go`.
- `qm resize` errors if the disk is not larger than the image's disk; use `+10G` for relative growth.
- `scsihw` defaults to `lsi`; set `scsihw: virtio-scsi-single` in `extra` for virtio-scsi.

No `plan`, `rm`, `ls`, `--dry-run`, state file, layering, prompts or remote mode. Full reference: [PLAN.md](PLAN.md).
