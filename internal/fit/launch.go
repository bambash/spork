package fit

// LaunchContext returns the context that a load of the input launches with,
// the same value that Evaluate checks. It is the setting, then the engine's
// default, then the model's stated context. Basalt's slot count does not
// multiply it. The second value is false when no context is known, when the
// engine has no coefficients, or when Evaluate answers the input with
// input_invalid: a negative value has no context of its own.
func LaunchContext(in Input, c Coefficients) (int64, bool) {
	st := newState(in, c)
	if !st.engineOK || hasReason(st.reasons, ReasonInputInvalid) {
		return 0, false
	}
	return st.launchContext()
}

// LaunchCacheTypes returns the names of the cache types of the keys and the
// values that a load of the input launches with. A name that the settings set
// wins. An empty setting takes the engine's default. An empty string means no
// name is known, or the engine has no coefficients. For an engine whose
// default cache type is an estimate, such as Basalt, which takes each model's
// own default, the name of an empty setting is the assumed default. It is not
// a fact of the model.
func LaunchCacheTypes(in Input, c Coefficients) (k, v string) {
	st := newState(in, c)
	if !st.engineOK {
		return "", ""
	}
	return st.launchTypes()
}
