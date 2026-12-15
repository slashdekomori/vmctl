# vmctl

Create a Proxmox VM from a YAML declaration and a qcow2 image. Runs on the node.

    vmctl create examples/base.yaml --name web-01 --ip 10.0.0.21/24 --images /mnt/images

Full plan, declaration reference and caveats: [PLAN.md](PLAN.md).
