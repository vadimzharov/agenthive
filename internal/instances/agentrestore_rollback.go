package instances

// AgentRollbackOptions are the caller's choices when restoring a backup over
// an existing agent. Credentials map IDs from the backup to replacements on
// this install; an empty replacement omits that credential.
type AgentRollbackOptions struct {
	Credentials     map[string]string `json:"credentials,omitempty"`
	RestoreSettings *bool             `json:"restoreSettings,omitempty"`
}

// RestoreSettingsEnabled applies the API default: restore settings unless the
// caller explicitly opts out.
func (o AgentRollbackOptions) RestoreSettingsEnabled() bool {
	return o.RestoreSettings == nil || *o.RestoreSettings
}

// AgentRestoreSettingChange is a display-safe difference between the current
// agent settings and the settings in a backup. Values are deliberately
// rendered by the caller without exposing secrets.
type AgentRestoreSettingChange struct {
	Field   string `json:"field"`
	Current string `json:"current"`
	Backup  string `json:"backup"`
}
