package cli

// The words of the fit for the command line. The daemon sends codes only
// (D77), so this file holds the words of the workbench for the terminal. The
// test of fit_words_test.go compares every text with the string table of the
// workbench, for Windows and for Linux (D1607-2).

// fitWord is the text of one code of the fit.
type fitWord struct {
	// key is the entry of web/src/strings/table.ts that holds the same text.
	key string
	// text is the text, and linux the text on Linux when it differs.
	text, linux string
	// own marks a text that differs from the workbench on purpose, because
	// the workbench tells the person to act on a part of the page there.
	own bool
}

// on returns the text for the system, a value of runtime.GOOS. The daemon
// runs on the machine of the command, so the system is the one of both.
func (w fitWord) on(system string) string {
	if system == "linux" && w.linux != "" {
		return w.linux
	}
	return w.text
}

// fitText returns the text of a code, or the fallback for a code that the
// command does not know, as from a newer daemon.
func fitText(words map[string]fitWord, code, system string, fallback fitWord) string {
	if w, ok := words[code]; ok {
		return w.on(system)
	}
	return fallback.on(system)
}

// fitLabelWords holds the labels of the fit, by wire code.
var fitLabelWords = map[string]fitWord{
	"fits":              {key: "serve.fit.label.fits", text: "Fits"},
	"streams_from_disk": {key: "serve.fit.label.streams_from_disk", text: "Streams from disk"},
	"tight":             {key: "serve.fit.label.tight", text: "Tight"},
	"will_not_fit":      {key: "serve.fit.label.will_not_fit", text: "Will not fit"},
}

// fitLimitNames holds the names of the limits, by wire code.
var fitLimitNames = map[string]fitWord{
	"commit_limit":     {key: "serve.fit.limitName.commit_limit", text: "Commit limit of Windows", linux: "Commit limit"},
	"disk":             {key: "serve.fit.limitName.disk", text: "Free disk space"},
	"gpu_memory":       {key: "serve.fit.limitName.gpu_memory", text: "GPU memory"},
	"locked_ram":       {key: "serve.fit.limitName.locked_ram", text: "Locked RAM"},
	"model_context":    {key: "serve.fit.limitName.model_context", text: "Context of the model"},
	"settings_context": {key: "serve.fit.limitName.settings_context", text: "Context of the settings"},
	"windows_ram":      {key: "serve.fit.limitName.windows_ram", text: "Free RAM of Windows", linux: "Free RAM"},
}

// fitLimitLines holds the sentences of the limits, by the wire code and the status joined with a dot.
var fitLimitLines = map[string]fitWord{
	"commit_limit.over":  {key: "serve.fit.limit.commit_limit.over", text: "Windows cannot commit this much memory.", linux: "The system cannot commit this much memory."},
	"commit_limit.tight": {key: "serve.fit.limit.commit_limit.tight", text: "The memory that Windows can commit is nearly used up.", linux: "The memory that the system can commit is nearly used up."},
	"disk.over":          {key: "serve.fit.limit.disk.over", text: "The disk does not have enough free space."},
	"disk.tight":         {key: "serve.fit.limit.disk.tight", text: "The disk is nearly full."},
	"gpu_memory.over":    {key: "serve.fit.limit.gpu_memory.over", text: "The GPU memory is too small for these settings."},
	"gpu_memory.tight":   {key: "serve.fit.limit.gpu_memory.tight", text: "The GPU memory is nearly full with these settings."},
	"locked_ram.over":    {key: "serve.fit.limit.locked_ram.over", text: "The driver cannot lock this much RAM."},
	"locked_ram.tight":   {key: "serve.fit.limit.locked_ram.tight", text: "The locked RAM is close to what the driver allows."},
	"windows_ram.over":   {key: "serve.fit.limit.windows_ram.over", text: "Windows does not have enough free RAM.", linux: "The system does not have enough free RAM."},
	"windows_ram.tight":  {key: "serve.fit.limit.windows_ram.tight", text: "The free RAM of Windows is nearly used up.", linux: "The free RAM is nearly used up."},
}

// fitReasonLines holds the sentences of the reasons, by wire code.
var fitReasonLines = map[string]fitWord{
	"coefficient_missing":     {key: "serve.fit.reason.coefficient_missing", text: "Spork has no measurement for this cache type, quantization, or engine."},
	"context_unknown":         {key: "serve.fit.reason.context_unknown", text: "Spork does not know the context length of this load."},
	"expert_share_unknown":    {key: "serve.fit.reason.expert_share_unknown", text: "Spork cannot tell how much of the model stays in RAM with these expert settings."},
	"input_invalid":           {key: "serve.fit.reason.input_invalid", text: "A setting has a value that Spork cannot read."},
	"kv_cache_too_small":      {key: "serve.fit.reason.kv_cache_too_small", text: "The cache is smaller than the context needs."},
	"kv_geometry_unknown":     {key: "serve.fit.reason.kv_geometry_unknown", text: "The model file does not say how large its context cache is."},
	"kv_inside_reserve":       {key: "serve.fit.reason.kv_inside_reserve", text: "With the expert cache, Spork cannot check a context above the engine default."},
	"kv_type_unknown":         {key: "serve.fit.reason.kv_type_unknown", text: "Spork does not know the cache type of this load."},
	"limit_ignores_context":   {key: "serve.fit.reason.limit_ignores_context", text: "A shorter context does not help with this limit."},
	"no_context_fits":         {key: "serve.fit.reason.no_context_fits", text: "Even the shortest context does not fit."},
	"page_file_below_share":   {key: "serve.fit.reason.page_file_below_share", text: "The page file is smaller than the GPU memory share. Loads can fail then."},
	"plan_gpu_busy":           {key: "serve.fit.reason.plan_gpu_busy", text: "The plan of the engine was made while the GPU was busy."},
	"ram_tier_engine_decides": {key: "serve.fit.reason.ram_tier_engine_decides", text: "The engine picks how much RAM the model uses when it loads, so Spork cannot check it."},
	"reading_missing":         {key: "serve.fit.reason.reading_missing", text: "Spork could not read a memory value of this machine."},
	"setting_not_modeled":     {key: "serve.fit.reason.setting_not_modeled", text: "A setting uses memory that Spork does not count."},
	"split_untested":          {key: "serve.fit.reason.split_untested", text: "The memory split of this machine was not measured, so Spork cannot check the locked RAM.", linux: "Spork has not measured how much RAM the driver locks on this machine, so it cannot check the locked RAM."},
	"weights_exceed_memory":   {key: "serve.fit.reason.weights_exceed_memory", text: "This model is larger than the GPU memory and the free RAM together. Basalt can then read a part of it from the disk while it replies."},
	"weights_gpu_only":        {key: "serve.fit.reason.weights_gpu_only", text: "The weights that Basalt must keep in the GPU memory are larger than the GPU memory of this machine."},
}

// fitStepLines holds the sentences of the next steps, by wire code.
var fitStepLines = map[string]fitWord{
	"check_settings":       {key: "serve.fit.step.check_settings", text: "Check the values in the launch settings.", own: true},
	"choose_model":         {key: "serve.fit.step.choose_model", text: "Choose another model. A shorter context does not help."},
	"expect_slow_replies":  {key: "serve.fit.step.expect_slow_replies", text: "Expect slower replies. A smaller model is faster."},
	"expect_slower":        {key: "serve.fit.step.expect_slower", text: "To keep it all in memory, close other programs or choose a smaller quantization."},
	"free_disk":            {key: "serve.fit.step.free_disk", text: "Free space on the disk that holds your models."},
	"free_ram":             {key: "serve.fit.step.free_ram", text: "Close programs that use a lot of memory, then run this command again.", own: true},
	"keep_default_context": {key: "serve.fit.step.keep_default_context", text: "Leave the context at the engine default."},
	"larger_kv_cache":      {key: "serve.fit.step.larger_kv_cache", text: "Set a larger cache memory, or a shorter context."},
	"larger_page_file":     {key: "serve.fit.step.larger_page_file", text: "Make the Windows page file larger than the GPU memory share."},
	"lower_ram_tier":       {key: "serve.fit.step.lower_ram_tier", text: "Set a smaller resident budget in the launch settings.", own: true},
	"open_doctor":          {key: "serve.fit.step.open_doctor", text: "Run spork doctor to see which reading is missing.", own: true},
	"remove_setting":       {key: "serve.fit.step.remove_setting", text: "Clear the memory settings that you changed to get a full check."},
	"set_context":          {key: "serve.fit.step.set_context", text: "Set a context length."},
	"set_expert_cache":     {key: "serve.fit.step.set_expert_cache", text: "Set an expert cache size in the launch settings, or clear Keep the experts in RAM.", own: true},
	"set_ram_tier":         {key: "serve.fit.step.set_ram_tier", text: "Set a resident budget in the launch settings.", own: true},
	"shorter_context":      {key: "serve.fit.step.shorter_context", text: "Set the context to {tokens} tokens or fewer."},
	"smaller_model":        {key: "serve.fit.step.smaller_model", text: "Choose a smaller quantization of this model."},
	"watch_first_load":     {key: "serve.fit.step.watch_first_load", text: "You can load it. Watch the memory on the Home page during the first load."},
}

// fitUnavailableLines holds the sentences of the reasons without a verdict, by wire code.
var fitUnavailableLines = map[string]fitWord{
	"check_failed":       {key: "serve.fit.unavailable.checkFailed", text: "Spork could not check the fit of this model. The log has the details."},
	"engine_not_checked": {key: "serve.fit.unavailable.engineNotChecked", text: "Spork found no usable copy of the engine for this model. Install one on the Engines tab of the Models page.", own: true},
	"engine_not_modeled": {key: "serve.fit.unavailable.engineNotModeled", text: "Spork cannot check the fit for this engine."},
	"machine_settling":   {key: "serve.fit.unavailable.machineSettling", text: "Spork has no fresh memory reading yet. Run the command again in a moment.", own: true},
	"no_idle_reading":    {key: "serve.fit.unavailable.noIdleReading", text: "Spork has no memory reading from before the running load. Unload the model to check another one."},
	"prep_running":       {key: "serve.fit.unavailable.prepRunning", text: "Spork checks the fit after the conversion ends."},
}

// fitBasisLines holds the sentences of the machine readings, by wire code.
var fitBasisLines = map[string]fitWord{
	"before_load": {key: "serve.fit.basis.before_load", text: "While a model is loaded, Spork uses the memory readings from before that load."},
	"current":     {key: "serve.fit.basis.current", text: "Spork uses the lowest free memory of the last minute."},
}

// fitStatusWords holds the words of the limit statuses, by wire code.
var fitStatusWords = map[string]fitWord{
	"over":    {key: "serve.fit.status.over", text: "Over"},
	"pass":    {key: "serve.fit.status.pass", text: "Passes"},
	"tight":   {key: "serve.fit.status.tight", text: "Tight"},
	"unknown": {key: "serve.fit.status.unknown", text: "Not known"},
}

// fitSourceWords holds the words of the sources of a number, by wire code.
var fitSourceWords = map[string]fitWord{
	"engine":   {key: "serve.fit.source.engine", text: "engine rule"},
	"estimate": {key: "serve.fit.source.estimate", text: "estimate"},
	"measured": {key: "serve.fit.source.measured", text: "measured"},
	"setting":  {key: "serve.fit.source.setting", text: "from the settings"},
}

// fitTermWords holds the names of the parts of a sum, by wire code.
var fitTermWords = map[string]fitWord{
	"commit_charge":        {key: "serve.fit.term.commit_charge", text: "Memory committed now"},
	"download":             {key: "serve.fit.term.download", text: "Download"},
	"engine_cache":         {key: "serve.fit.term.engine_cache", text: "Engine cache on disk"},
	"engine_process":       {key: "serve.fit.term.engine_process", text: "Engine process"},
	"engine_ram":           {key: "serve.fit.term.engine_ram", text: "RAM of the engine"},
	"expert_cache":         {key: "serve.fit.term.expert_cache", text: "Expert cache"},
	"expert_cache_reserve": {key: "serve.fit.term.expert_cache_reserve", text: "Reserve of the expert cache"},
	"gpu_allocations":      {key: "serve.fit.term.gpu_allocations", text: "GPU memory that the engine takes"},
	"gpu_overhead":         {key: "serve.fit.term.gpu_overhead", text: "Engine overhead on the GPU"},
	"kv_cache":             {key: "serve.fit.term.kv_cache", text: "Context cache"},
	"kv_cache_shortfall":   {key: "serve.fit.term.kv_cache_shortfall", text: "Cache that the context needs beyond the fixed size"},
	"kv_locked":            {key: "serve.fit.term.kv_locked", text: "Context cache in locked RAM"},
	"kv_ram":               {key: "serve.fit.term.kv_ram", text: "Context cache in RAM"},
	"ram_floor":            {key: "serve.fit.term.ram_floor", text: "RAM kept free"},
	"ram_tier":             {key: "serve.fit.term.ram_tier", text: "Weights kept in RAM"},
	"weights_gpu":          {key: "serve.fit.term.weights_gpu", text: "Weights on the GPU"},
	"weights_ram":          {key: "serve.fit.term.weights_ram", text: "Weights in RAM"},
}

// fitPlanLines holds the sentences of the engine plan, by wire code.
var fitPlanLines = map[string]fitWord{
	"ignored_gpu_busy": {key: "serve.fit.plan.ignored_gpu_busy", text: "The engine's plan was ignored, because the GPU was busy."},
	"none":             {key: "serve.fit.plan.none", text: "The engine gave no plan for this load."},
	"used":             {key: "serve.fit.plan.used", text: "The engine's own plan set the memory of this load."},
}

// fitSettingSources holds the places of a setting, by wire code.
var fitSettingSources = map[string]fitWord{
	"saved":           {key: "serve.launch.source.saved", text: "saved setting"},
	"default_context": {key: "serve.launch.source.defaultContext", text: "full context of the model"},
	"proposal":        {key: "serve.launch.source.proposal", text: "proposed for this machine"},
	"request":         {key: "serve.launch.source.request", text: "set for this load"},
	"recipe":          {key: "serve.launch.source.recipe", text: "recipe"},
}

// fitLines holds the sentences of one line each. Its keys name the table entry without its prefix.
var fitLines = map[string]fitWord{
	"fits":              {key: "serve.fit.line.fits", text: "Fits this machine with these settings."},
	"streams":           {key: "serve.fit.line.streams", text: "Fits, but {size} of the model is read from the disk while it runs. Replies are slower."},
	"room":              {key: "serve.fit.line.room", text: "Conversations of up to {tokens} tokens fit beside the model."},
	"tight":             {key: "serve.fit.line.tight", text: "This load may fail."},
	"willNotFit":        {key: "serve.fit.line.willNotFit", text: "This load needs more memory than the machine has."},
	"besideLoad":        {key: "serve.fit.besideLoad", text: "Spork expects this load to fail. You can still load it."},
	"nextStep":          {key: "serve.fit.nextStep", text: "Next step:"},
	"unknown":           {key: "serve.fit.unknown", text: "Not known"},
	"unknown.line":      {key: "serve.fit.unknown.line", text: "This command does not know this result. Restart Spork, so that the daemon and the command have the same version.", own: true},
	"trail.context":     {key: "serve.fit.trail.context", text: "Context checked: {tokens} tokens"},
	"trail.largest":     {key: "serve.fit.trail.largest", text: "Longest context with {type}: {tokens} tokens"},
	"trail.largestNone": {key: "serve.fit.trail.largestNone", text: "Longest context with {type}: none"},
	"trail.tightAbove":  {key: "serve.fit.trail.tightAbove", text: "Tight above {size}"},
	"trail.termSource":  {key: "serve.fit.trail.termSource", text: "{term}, {source}"},
	"launch.defaults":   {key: "serve.launch.defaults", text: "The engine runs with its default settings."},
}
