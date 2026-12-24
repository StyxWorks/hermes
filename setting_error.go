package notify

// SettingError reports a setting that a built-in provider rejects. It never
// holds the value.
type SettingError struct {
	_ struct{}

	// Provider is the registered name of the provider.
	Provider string
	// Key is the config key. For an ExactlyOne group of a Description it is the
	// group's first key.
	Key string
	// Err is the fixed message.
	Err error
}

// Error returns the text of Err, or a fixed fallback if Err is nil.
func (e *SettingError) Error() string {
	if e.Err == nil {
		return "notify: invalid setting"
	}
	return e.Err.Error()
}

// Unwrap returns Err.
func (e *SettingError) Unwrap() error { return e.Err }
