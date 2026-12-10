// type_list: lists composed types (item types, enums, relations), sorted by code.
// Params:
//   prefix  code prefix, case-insensitive (optional)
//   regex   Java regex matched against the whole code (optional)
//   limit   maximum number of types returned (required, > 0)
// Returns: {"types": [{"code": "Product", "kind": "ComposedType", "supertype": "GenericItem",
//           "abstract": false}], "truncated": false}
import groovy.json.JsonOutput

// Throw an Exception, not `assert`: HAC reports Exceptions as a stacktrace but
// turns an AssertionError into an HTML error page.
if (!(params.limit instanceof Number) || params.limit <= 0) {
    throw new IllegalArgumentException('limit must be a positive number')
}
def prefix = (params.prefix ?: '').toLowerCase()
def pattern = params.regex ? java.util.regex.Pattern.compile(params.regex) : null

def all = flexibleSearchService.search('SELECT {pk} FROM {ComposedType}').result
    .findAll { (!prefix || it.code.toLowerCase().startsWith(prefix)) &&
               (!pattern || pattern.matcher(it.code).matches()) }
    .sort { it.code }

def types = all.take(params.limit as int).collect {
    [code: it.code, kind: it.itemtype, supertype: it.superType?.code,
     abstract: it.abstract == Boolean.TRUE]
}
return JsonOutput.toJson([types: types, truncated: all.size() > params.limit])
