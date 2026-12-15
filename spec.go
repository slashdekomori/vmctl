package main

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// placeholder marks a value that must be supplied on the command line.
const placeholder = "?"

// scalarKeys are the top-level keys that hold a single value. Each one is
// also accepted as a command line flag: --key value.
var scalarKeys = []string{
	"name", "vmid", "image", "storage", "cores", "memory", "disk",
	"bridge", "ip", "gw", "user", "start",
}

const (
	keySSHKeys = "ssh_keys" // list of public key file paths; flag: comma separated
	keyExtra   = "extra"    // raw passthrough to `qm create`; file only
)

// requiredKeys must be present (and filled) after flags are applied.
var requiredKeys = []string{"name", "vmid", "image", "storage", "bridge"}

var (
	// A bare ? is YAML's "complex key" indicator and does not parse as a value,
	// so lines whose whole value is ? (or list items that are ?) are quoted first.
	rePlaceholderValue = regexp.MustCompile(`(?m)^(\s*(?:-|[A-Za-z_][A-Za-z0-9_-]*:))[ \t]+\?[ \t]*(#.*)?$`)

	reImagePart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	reExtraKey  = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
)

// Spec is a fully resolved, validated declaration for one VM.
type Spec struct {
	Name     string
	VMID     int  // valid only if AutoVMID is false
	AutoVMID bool // vmid: auto
	Image    string
	Storage  string
	Cores    string
	Memory   string
	Disk     string
	Bridge   string
	IP       string // "dhcp" or CIDR; empty = no ipconfig0
	GW       string
	User     string
	SSHKeys  []string // file paths
	Start    bool
	Extra    map[string]string
}

// flagKeys lists every key accepted as --key on the command line.
func flagKeys() []string {
	return append(append([]string{}, scalarKeys...), keySSHKeys)
}

func scalarString(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case int, int64, uint64, float64, bool:
		return fmt.Sprint(t), true
	}
	return "", false
}

// parseSpec merges the YAML declaration with flags and validates the result.
// Flags win over file values. It reports every problem it finds at once.
func parseSpec(data []byte, flags map[string]string) (*Spec, error) {
	var raw map[string]any
	data = rePlaceholderValue.ReplaceAll(data, []byte(`$1 "?" $2`))
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}
	if raw == nil {
		raw = map[string]any{}
	}

	known := map[string]bool{keySSHKeys: true, keyExtra: true}
	for _, k := range scalarKeys {
		known[k] = true
	}
	var unknown []string
	for k := range raw {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("unknown key(s) in file: %s", strings.Join(unknown, ", "))
	}

	var problems []string
	var unfilled []string

	// scalars: file first, flags override
	vals := map[string]string{}
	for _, k := range scalarKeys {
		if v, ok := raw[k]; ok {
			s, ok := scalarString(v)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: must be a single value (use %q to require a flag)", k, placeholder))
			} else {
				vals[k] = s
			}
		}
		if f, ok := flags[k]; ok {
			vals[k] = f
		}
	}

	// ssh_keys
	var keys []string
	keysUnfilled := false
	if v, ok := raw[keySSHKeys]; ok {
		switch t := v.(type) {
		case []any:
			for _, item := range t {
				s, ok := scalarString(item)
				switch {
				case !ok || s == "":
					problems = append(problems, "ssh_keys: entries must be non-empty file paths")
				case s == placeholder:
					keysUnfilled = true
				default:
					keys = append(keys, s)
				}
			}
		case string:
			if t == placeholder {
				keysUnfilled = true
			} else {
				problems = append(problems, "ssh_keys: must be a list of file paths")
			}
		default:
			problems = append(problems, "ssh_keys: must be a list of file paths")
		}
	}
	if f, ok := flags[keySSHKeys]; ok {
		keys, keysUnfilled = nil, false
		for _, p := range strings.Split(f, ",") {
			if p = strings.TrimSpace(p); p != "" {
				keys = append(keys, p)
			}
		}
	}
	if keysUnfilled {
		unfilled = append(unfilled, keySSHKeys)
	}

	// extra
	extra := map[string]string{}
	if v, ok := raw[keyExtra]; ok && v != nil {
		m, ok := v.(map[string]any)
		if !ok {
			problems = append(problems, "extra: must be a map of qm options")
		} else {
			for k, ev := range m {
				s, sok := scalarString(ev)
				switch {
				case !reExtraKey.MatchString(k):
					problems = append(problems, fmt.Sprintf("extra.%s: invalid option name", k))
				case !sok:
					problems = append(problems, fmt.Sprintf("extra.%s: must be a single value", k))
				case s == placeholder:
					problems = append(problems, fmt.Sprintf("extra.%s: '?' is not allowed here (extra cannot be set by flag)", k))
				default:
					extra[k] = s
				}
			}
		}
	}

	// unfilled placeholders and missing required keys
	for _, k := range scalarKeys {
		if vals[k] == placeholder {
			unfilled = append(unfilled, k)
		}
	}
	for _, k := range requiredKeys {
		if _, ok := vals[k]; !ok {
			problems = append(problems, fmt.Sprintf("missing required key: %s", k))
		}
	}

	s := &Spec{
		Name:    vals["name"],
		Image:   vals["image"],
		Storage: vals["storage"],
		Cores:   vals["cores"],
		Memory:  vals["memory"],
		Disk:    vals["disk"],
		Bridge:  vals["bridge"],
		IP:      vals["ip"],
		GW:      vals["gw"],
		User:    vals["user"],
		SSHKeys: keys,
		Extra:   extra,
		Start:   true,
	}

	// typed / semantic checks, only on values that are actually filled
	filled := func(k string) bool { v, ok := vals[k]; return ok && v != placeholder }

	if filled("vmid") {
		if vals["vmid"] == "auto" {
			s.AutoVMID = true
		} else if n, err := strconv.Atoi(vals["vmid"]); err != nil || n < 100 {
			problems = append(problems, fmt.Sprintf("vmid: %q must be a number >= 100 or \"auto\"", vals["vmid"]))
		} else {
			s.VMID = n
		}
	}
	if filled("start") {
		b, err := strconv.ParseBool(vals["start"])
		if err != nil {
			problems = append(problems, fmt.Sprintf("start: %q is not a boolean", vals["start"]))
		}
		s.Start = b
	}
	if filled("image") {
		name, ver := splitImageRef(vals["image"])
		if !reImagePart.MatchString(name) || (ver != "" && !reImagePart.MatchString(ver)) {
			problems = append(problems, fmt.Sprintf("image: %q must look like name or name@version", vals["image"]))
		}
	}
	if filled("ip") && s.IP != "dhcp" {
		if _, _, err := net.ParseCIDR(s.IP); err != nil {
			problems = append(problems, fmt.Sprintf("ip: %q must be \"dhcp\" or a CIDR like 10.0.0.21/24", s.IP))
		}
	}
	if filled("gw") {
		if net.ParseIP(s.GW) == nil {
			problems = append(problems, fmt.Sprintf("gw: %q is not an IP address", s.GW))
		}
		if s.IP == "" || s.IP == "dhcp" {
			problems = append(problems, "gw: only valid together with a static ip")
		}
	}

	if len(unfilled) > 0 || len(problems) > 0 {
		var b strings.Builder
		if len(unfilled) > 0 {
			b.WriteString("unfilled values, pass them as flags:\n")
			for _, k := range unfilled {
				fmt.Fprintf(&b, "  --%s VALUE\n", k)
			}
		}
		for _, p := range problems {
			fmt.Fprintf(&b, "%s\n", p)
		}
		return nil, fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
	}
	return s, nil
}

// splitImageRef splits "name@version" into its parts. Version is "" for bare names.
func splitImageRef(ref string) (name, version string) {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref[:i], ref[i+1:]
	}
	return ref, ""
}
