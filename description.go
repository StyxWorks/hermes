package notify

import (
	"slices"
	"sync"
)

// Category groups providers, for example in a host's list of them. A provider
// may have several; the first decides where it is listed. A host lists an
// unknown value under "other".
type Category string

// The categories a Description may report.
const (
	// CategoryPush is for push notification services.
	CategoryPush Category = "push"
	// CategoryChat is for chat services.
	CategoryChat Category = "chat"
	// CategoryEmail is for email delivery.
	CategoryEmail Category = "email"
	// CategorySMS is for text messaging services.
	CategorySMS Category = "sms"
	// CategoryDevOps is for development and operations tools.
	CategoryDevOps Category = "devops"
	// CategorySocial is for social networks.
	CategorySocial Category = "social"
	// CategoryMedia is for media services.
	CategoryMedia Category = "media"
	// CategoryAutomation is for automation tools and generic receivers.
	CategoryAutomation Category = "automation"
)

// Connection says who opens the network connection, and how. A host treats an
// unknown value as unsupported.
type Connection string

// The connections a Description may report.
const (
	// ConnectionHTTP sends through the host's *transport.Wrapper.
	ConnectionHTTP Connection = "http"
	// ConnectionHost hands the message to host code, which delivers it (the
	// email provider's Mailer).
	ConnectionHost Connection = "host"
	// ConnectionDirect is for a provider that speaks its own protocol over a
	// connection opened by a dialer the host supplies.
	ConnectionDirect Connection = "direct"
)

// InputType is the kind of value a setting takes, and the Go types accepted for
// it. A host treats an unknown value as unsupported.
type InputType string

// The input types a Setting may have.
const (
	// InputString takes a string.
	InputString InputType = "string"
	// InputMultiline takes a string that may span several lines.
	InputMultiline InputType = "multiline"
	// InputURL takes a string holding a URL.
	InputURL InputType = "url"
	// InputSelect takes a string, and the setting's Choices are the values to
	// offer. New rejects any other value, except for "template", which takes
	// any string: an unknown one is read as unset.
	InputSelect InputType = "select"
	// InputList takes a []string, or a []any of strings.
	InputList InputType = "list"
	// InputNumber takes an int, an int64 or a whole float64.
	InputNumber InputType = "number"
	// InputBool takes a bool.
	InputBool InputType = "bool"
	// InputObject takes a Go value built by the host; a user never types it.
	InputObject InputType = "object"
)

// Choice is one value of an InputSelect setting.
type Choice struct {
	_ struct{}

	// Value is what to store and pass, exactly.
	Value string
	// Label is the English text to show.
	Label string
}

// Setting describes one key of the config map passed to New.
type Setting struct {
	_ struct{} // forces keyed literals, so fields can be added

	// Key is the config key.
	Key string
	// Label is the English name of the setting.
	Label string
	// Type is the kind of value the setting takes.
	Type InputType
	// Required reports that New needs the setting.
	Required bool
	// Secret reports that a host should mask the value and store it sealed.
	Secret bool
	// Destination reports that a change can change which server receives the
	// request or a credential, or which recipient, room, channel, topic or
	// thread receives the message.
	Destination bool
	// Advanced reports that a form may collapse the setting.
	Advanced bool
	// HostProvided reports that the host's code supplies the value, not the
	// user.
	HostProvided bool
	// Needs is the key of a HostProvided setting of the same Description, which
	// must be supplied whenever this setting is on: a bool that is true, or any
	// other type that is non-empty. A host offers this setting only if it can
	// supply that one. Empty means there is no such dependency.
	Needs string
	// FormerKeys lists earlier names of Key, which New rejects.
	FormerKeys []FormerKey
	// Help is a longer English explanation.
	Help string
	// Example is an obviously fake value that New accepts; for InputList, one
	// element. It is empty for select, bool, multiline, object and HostProvided
	// settings.
	Example string
	// Default is the value used when the setting is unset, in string form. On a
	// select, a non-empty Default is one of Choices, and an empty one means the
	// select may be left unset.
	Default string
	// Choices lists the values of an InputSelect setting, and is empty for
	// every other type.
	Choices []Choice
}

// FormerKey is an earlier name of a setting, for a host migrating stored
// settings.
type FormerKey struct {
	_ struct{}

	// Key is the old config key.
	Key string
	// Note is empty when a stored value works unchanged under the new key, and
	// otherwise says what differs.
	Note string
}

// Description tells a host application what a provider is and which settings it
// takes, so that the host can list providers and draw a settings form without
// code for each one. All text is English.
type Description struct {
	_ struct{}

	// Name is the registered provider name.
	Name string
	// DisplayName is the name of the service as shown to a user.
	DisplayName string
	// Categories holds at least one category; the first is the primary one.
	Categories []Category
	// Connection says who opens the network connection.
	Connection Connection
	// SelfHosted reports that the user supplies their own server.
	SelfHosted bool
	// HostCode says what the host must write beyond settings and a transport.
	// It is empty if there is nothing.
	HostCode string
	// Settings lists every key the factory accepts, in form order. A provider
	// supports message templates if it has a "template" key.
	Settings []Setting
	// ExactlyOne holds groups of keys; in each group exactly one must be set.
	ExactlyOne [][]string
}

var (
	descriptionsMu sync.RWMutex
	descriptions   = map[string]Description{}
)

// RegisterDescription stores a copy of d under d.Name, which is normalised as
// Register and New normalise a name. It is for a provider's init(), and does not
// register a provider by itself. A provider without a description stays valid.
//
// RegisterDescription panics if the name is empty or already has a description,
// as Register does.
func RegisterDescription(d Description) {
	d = d.clone()
	d.Name = normalizeName(d.Name)
	if d.Name == "" {
		panic("notify: RegisterDescription called with empty name")
	}
	descriptionsMu.Lock()
	defer descriptionsMu.Unlock()
	if _, exists := descriptions[d.Name]; exists {
		panic("notify: RegisterDescription called twice for provider " + d.Name)
	}
	descriptions[d.Name] = d
}

// Describe returns a deep copy of the description of name (case-insensitive), or
// false if there is none. To list providers, call Describe for each of
// RegisteredTypes.
func Describe(name string) (Description, bool) {
	descriptionsMu.RLock()
	defer descriptionsMu.RUnlock()
	d, ok := descriptions[normalizeName(name)]
	return d.clone(), ok
}

// clone returns a copy of d that shares no memory with it.
func (d Description) clone() Description {
	d.Categories = slices.Clone(d.Categories)
	d.Settings = slices.Clone(d.Settings)
	for i := range d.Settings {
		d.Settings[i].FormerKeys = slices.Clone(d.Settings[i].FormerKeys)
		d.Settings[i].Choices = slices.Clone(d.Settings[i].Choices)
	}
	d.ExactlyOne = slices.Clone(d.ExactlyOne)
	for i := range d.ExactlyOne {
		d.ExactlyOne[i] = slices.Clone(d.ExactlyOne[i])
	}
	return d
}
