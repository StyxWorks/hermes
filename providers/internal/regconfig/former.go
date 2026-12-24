package regconfig

import (
	"fmt"

	notify "github.com/styxworks/hermes"
)

// CheckFormerKeys returns a *notify.SettingError, naming the new key, if config
// holds a former name of one of d's settings, whatever its value.
func CheckFormerKeys(d notify.Description, config map[string]any) error {
	for _, s := range d.Settings {
		for _, former := range s.FormerKeys {
			if _, present := config[former.Key]; present {
				return &notify.SettingError{
					Provider: d.Name,
					Key:      s.Key,
					Err:      fmt.Errorf("%s: config[%q] was renamed to config[%q]", d.Name, former.Key, s.Key),
				}
			}
		}
	}
	return nil
}
