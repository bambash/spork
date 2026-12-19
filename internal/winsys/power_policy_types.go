package winsys

// powerPolicyRoot is the registry key of the local machine under which group
// policy keeps the power settings that it sets: one subkey for each setting,
// named by the GUID of the setting.
const powerPolicyRoot = `SOFTWARE\Policies\Microsoft\Power\PowerSettings\`

// powerPolicyPlace returns the key and the value name under which group
// policy sets a value: ACSettingIndex for AC power, DCSettingIndex for
// battery power.
func powerPolicyPlace(value powerValue) (key, name string) {
	name = "ACSettingIndex"
	if value.source == PowerSourceBattery {
		name = "DCSettingIndex"
	}
	return powerPolicyRoot + value.setting.String(), name
}
