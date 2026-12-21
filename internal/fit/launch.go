package fit

// LaunchContext returns the context that a load of the input launches with,
// the same value that Evaluate checks. It is the setting, then the engine's
// default, then the model's stated context. Basalt's slot count does not
// multiply it. The second value is false when no context is known, or when
// the engine has no coefficients.
func LaunchContext(in Input, c Coefficients) (int64, bool) {
	st := newState(in, c)
	if !st.engineOK {
		return 0, false
	}
	return st.launchContext()
}

// LaunchCacheTypes returns the names of the cache types of the keys and the
// values that a load of the input launches with. A name that the settings set
// wins. An empty setting takes the engine's default. An empty string means no
// name is known, or the engine has no coefficients.
func LaunchCacheTypes(in Input, c Coefficients) (k, v string) {
	st := newState(in, c)
	if !st.engineOK {
		return "", ""
	}
	return st.launchTypes()
}
