package tabby

import (
	"errors"
	"fmt"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// Profile is a saved SSH profile. Group is the group ID; GroupName is its
// display name (or the ID when the referenced group does not exist).
type Profile struct {
	ID, Name, Group, GroupName string
	Options                    Options
}

// Options contains effective SSH settings. PrivateKeys are verbatim Tabby key
// references, which need not be local file paths. Passwords and secrets are
// never returned. Forwarding rules and scripts are not interpreted.
type Options struct {
	Host, User, Auth string
	Port             int
	PrivateKeys      []string

	JumpHost, ProxyCommand        string
	SocksProxyHost, HTTPProxyHost string
	SocksProxyPort, HTTPProxyPort int
	AgentForward, X11             bool
	HasForwardedPorts             bool
}

// HasUnsupportedRouting reports if direct SSH would ignore a configured
// Tabby proxy or jump host. A nonzero proxy port alone is treated as invalid routing
// rather than silently falling back to a direct connection.
func (o Options) HasUnsupportedRouting() bool {
	return o.JumpHost != "" || o.ProxyCommand != "" ||
		o.SocksProxyHost != "" || o.SocksProxyPort != 0 ||
		o.HTTPProxyHost != "" || o.HTTPProxyPort != 0
}

var (
	errInvalidYAML = errors.New("invalid Tabby config YAML")
	errType        = errors.New("unexpected type")
)

func parseProfiles(root *yaml.Node) ([]Profile, error) {
	return parseProfilesWithPasswords(root, nil)
}

func parseProfilesWithPasswords(root *yaml.Node, passwords *[]string) ([]Profile, error) {
	var config struct {
		Profiles        []yaml.Node `yaml:"profiles"`
		Groups          []yaml.Node `yaml:"groups"`
		ProfileDefaults yaml.Node   `yaml:"profileDefaults"`
	}
	if root.Decode(&config) != nil {
		return nil, errors.New("invalid Tabby profiles, groups, or defaults")
	}
	global, err := sshDefaults(&config.ProfileDefaults)
	if err != nil {
		return nil, errors.New("invalid Tabby global SSH defaults")
	}
	base := Options{User: "root", Port: 22}
	if err := global.apply(&base); err != nil {
		return nil, fmt.Errorf("invalid Tabby global SSH default %s", err)
	}
	type group struct {
		ID       string    `yaml:"id"`
		Name     *string   `yaml:"name"`
		Defaults yaml.Node `yaml:"defaults"`
	}
	groups := make(map[string]group, len(config.Groups))
	for i := range config.Groups {
		var g group
		if !isMapping(&config.Groups[i]) || config.Groups[i].Decode(&g) != nil {
			return nil, fmt.Errorf("invalid Tabby group at index %d", i)
		}
		if _, ok := groups[g.ID]; !ok {
			groups[g.ID] = g // Tabby uses the first matching group.
		}
	}

	var result []Profile
	for i := range config.Profiles {
		node := &config.Profiles[i]
		var header struct {
			Type string `yaml:"type"`
		}
		if !isMapping(node) || node.Decode(&header) != nil {
			return nil, fmt.Errorf("invalid Tabby profile at index %d", i)
		}
		if header.Type != "ssh" {
			continue
		}
		var raw struct {
			ID      string    `yaml:"id"`
			Name    string    `yaml:"name"`
			Group   string    `yaml:"group"`
			Options yaml.Node `yaml:"options"`
		}
		if node.Decode(&raw) != nil {
			return nil, fmt.Errorf("invalid Tabby SSH profile at index %d", i)
		}
		p := Profile{ID: raw.ID, Name: raw.Name, Group: raw.Group, GroupName: raw.Group, Options: base}
		var groupDefaults optionNodes
		if g, ok := groups[p.Group]; ok {
			if g.Name != nil {
				p.GroupName = *g.Name
			}
			groupDefaults, err = sshDefaults(&g.Defaults)
			if err != nil {
				return nil, fmt.Errorf("invalid Tabby group SSH defaults for profile at index %d", i)
			}
			if err := groupDefaults.apply(&p.Options); err != nil {
				return nil, fmt.Errorf("invalid Tabby group SSH default %s for profile at index %d", err, i)
			}
		}
		opts, err := parseOptions(&raw.Options)
		if err != nil {
			return nil, fmt.Errorf("invalid Tabby SSH options for profile at index %d", i)
		}
		if err := opts.apply(&p.Options); err != nil {
			return nil, fmt.Errorf("invalid Tabby SSH option %s for profile at index %d", err, i)
		}
		if passwords != nil {
			var password string
			global.applyPassword(&password)
			groupDefaults.applyPassword(&password)
			opts.applyPassword(&password)
			*passwords = append(*passwords, password)
		}
		result = append(result, p)
	}
	return result, nil
}

func sshDefaults(node *yaml.Node) (optionNodes, error) {
	if isNull(node) {
		return optionNodes{}, nil
	}
	var defaults struct {
		SSH yaml.Node `yaml:"ssh"`
	}
	if !isMapping(node) || node.Decode(&defaults) != nil {
		return optionNodes{}, errType
	}
	if isNull(&defaults.SSH) {
		return optionNodes{}, nil
	}
	var ssh struct {
		Options yaml.Node `yaml:"options"`
	}
	if !isMapping(&defaults.SSH) || defaults.SSH.Decode(&ssh) != nil {
		return optionNodes{}, errType
	}
	return parseOptions(&ssh.Options)
}

type optionNodes struct {
	Password       yaml.Node `yaml:"password"`
	Host           yaml.Node `yaml:"host"`
	Port           yaml.Node `yaml:"port"`
	User           yaml.Node `yaml:"user"`
	Auth           yaml.Node `yaml:"auth"`
	PrivateKeys    yaml.Node `yaml:"privateKeys"`
	JumpHost       yaml.Node `yaml:"jumpHost"`
	ProxyCommand   yaml.Node `yaml:"proxyCommand"`
	SocksProxyHost yaml.Node `yaml:"socksProxyHost"`
	SocksProxyPort yaml.Node `yaml:"socksProxyPort"`
	HTTPProxyHost  yaml.Node `yaml:"httpProxyHost"`
	HTTPProxyPort  yaml.Node `yaml:"httpProxyPort"`
	AgentForward   yaml.Node `yaml:"agentForward"`
	X11            yaml.Node `yaml:"x11"`
	ForwardedPorts yaml.Node `yaml:"forwardedPorts"`
}

func parseOptions(node *yaml.Node) (optionNodes, error) {
	var opts optionNodes
	if !isNull(node) && (!isMapping(node) || node.Decode(&opts) != nil) {
		return opts, errType
	}
	return opts, nil
}

func (n optionNodes) apply(o *Options) error {
	for _, f := range []struct {
		name string
		node *yaml.Node
		dest *string
	}{
		{"host", &n.Host, &o.Host}, {"user", &n.User, &o.User}, {"auth", &n.Auth, &o.Auth},
		{"jumpHost", &n.JumpHost, &o.JumpHost}, {"proxyCommand", &n.ProxyCommand, &o.ProxyCommand},
		{"socksProxyHost", &n.SocksProxyHost, &o.SocksProxyHost}, {"httpProxyHost", &n.HTTPProxyHost, &o.HTTPProxyHost},
	} {
		if f.node.Kind == 0 {
			continue
		}
		if isNull(f.node) {
			*f.dest = ""
		} else if err := readString(f.node, f.dest); err != nil {
			return errors.New(f.name)
		}
	}
	for _, f := range []struct {
		name string
		node *yaml.Node
		dest *int
		zero int
	}{
		{"port", &n.Port, &o.Port, 22}, {"socksProxyPort", &n.SocksProxyPort, &o.SocksProxyPort, 0},
		{"httpProxyPort", &n.HTTPProxyPort, &o.HTTPProxyPort, 0},
	} {
		if f.node.Kind == 0 {
			continue
		}
		node := deref(f.node)
		switch node.ShortTag() {
		case "!!null":
			*f.dest = f.zero
		case "!!int":
			if node.Decode(f.dest) != nil {
				return errors.New(f.name)
			}
		case "!!str":
			// A decimal string is also usable as a Tabby direct SSH port.
			value, err := strconv.Atoi(node.Value)
			if err != nil {
				return errors.New(f.name)
			}
			*f.dest = value
		default:
			return errors.New(f.name)
		}
	}
	if n.AgentForward.Kind != 0 && readBool(&n.AgentForward, &o.AgentForward) != nil {
		return errors.New("agentForward")
	}
	if n.X11.Kind != 0 && readBool(&n.X11, &o.X11) != nil {
		return errors.New("x11")
	}
	if n.PrivateKeys.Kind != 0 {
		node := deref(&n.PrivateKeys)
		if isNull(node) {
			o.PrivateKeys = nil
		} else {
			if node.Kind != yaml.SequenceNode {
				return errors.New("privateKeys")
			}
			o.PrivateKeys = make([]string, len(node.Content))
			for i, item := range node.Content {
				if readString(item, &o.PrivateKeys[i]) != nil {
					return errors.New("privateKeys")
				}
			}
		}
	}
	if n.ForwardedPorts.Kind != 0 {
		node := deref(&n.ForwardedPorts)
		if !isNull(node) && node.Kind != yaml.SequenceNode {
			return errors.New("forwardedPorts")
		}
		o.HasForwardedPorts = node.Kind == yaml.SequenceNode && len(node.Content) > 0
	}
	return nil
}

func deref(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.DocumentNode && len(node.Content) == 1 {
		node = node.Content[0]
	}
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	return node
}

func isNull(node *yaml.Node) bool {
	node = deref(node)
	return node.Kind == 0 || node.ShortTag() == "!!null"
}

func isMapping(node *yaml.Node) bool { return deref(node).Kind == yaml.MappingNode }

func readString(node *yaml.Node, dest *string) error {
	node = deref(node)
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" {
		return errType
	}
	*dest = node.Value
	return nil
}

func readBool(node *yaml.Node, dest *bool) error {
	node = deref(node)
	if isNull(node) {
		*dest = false
		return nil
	}
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!bool" {
		return errType
	}
	return node.Decode(dest)
}

// Tabby treats non-string or null options.password as no configured password.
func (n optionNodes) applyPassword(password *string) {
	if n.Password.Kind == 0 {
		return
	}
	*password = ""
	_ = readString(&n.Password, password)
}
