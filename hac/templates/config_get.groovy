// config_get: reads configuration properties.
// Params:
//   keys   list of exact keys (optional)
//   prefix key prefix, e.g. "mail." (optional)
//   regex  Java regex matched against the whole key (optional)
//   limit  maximum number of properties returned (required, > 0)
// With no keys, prefix or regex, every property is returned (up to limit).
// Returns: {"properties": {"key": "value", ...}, "truncated": false}
import de.hybris.platform.util.Config
import groovy.json.JsonOutput

// Throw an Exception, not `assert`: HAC only reports Exceptions as a stacktrace;
// an AssertionError (an Error) turns into an HTML error page.
if (!(params.limit instanceof Number) || params.limit <= 0) {
    throw new IllegalArgumentException('limit must be a positive number')
}

def all = Config.getAllParameters()
def keys = params.keys ?: []
def prefix = params.prefix ?: ''
def pattern = params.regex ? java.util.regex.Pattern.compile(params.regex) : null

def selected = new TreeMap<String, String>()
def truncated = false
all.keySet().sort().each { key ->
    if (truncated) return
    if (keys && !keys.contains(key)) return
    if (prefix && !key.startsWith(prefix)) return
    if (pattern && !pattern.matcher(key).matches()) return
    if (selected.size() >= params.limit) {
        truncated = true
        return
    }
    selected[key] = all[key]
}
return JsonOutput.toJson([properties: selected, truncated: truncated])
