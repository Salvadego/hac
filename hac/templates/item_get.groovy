// item_get: loads the item with a PK and returns its readable attributes as strings.
// Params:
//   pk  the item's PK (required)
// Returns: {"pk": "8796093055008", "type": "Language", "attributes": {"isocode": "en", ...}}
// Item references become "Type pk", collections show at most 20 elements and every value is
// cut at 500 characters.
import de.hybris.platform.core.PK
import de.hybris.platform.core.model.ItemModel
import groovy.json.JsonOutput

final int ELEMENTS_MAX = 20
final int CHARS_MAX = 500

if (!(params.pk instanceof String) || !(params.pk ==~ /\d{1,19}/)) {
    throw new IllegalArgumentException('pk must be a number')
}

def describe
describe = { value ->
    if (value == null) return null
    if (value instanceof ItemModel) return "${value.itemtype} ${value.pk}".toString()
    if (value instanceof Collection) {
        def shown = value.take(ELEMENTS_MAX).collect { describe(it) }
        if (value.size() > ELEMENTS_MAX) shown << "... ${value.size() - ELEMENTS_MAX} more".toString()
        return shown
    }
    if (value instanceof Date) return value.toInstant().toString()
    def text = value.toString()
    return text.length() > CHARS_MAX ? text.take(CHARS_MAX) + '...' : text
}

def item
try {
    item = modelService.get(PK.parse(params.pk))
} catch (Exception e) {
    throw new IllegalArgumentException("no item with pk ${params.pk} (${e.message})".toString())
}
def type = typeService.getComposedTypeForCode(item.itemtype)
def attributes = new TreeMap()
typeService.getAttributeDescriptorsForType(type).findAll { it.readable }.each { ad ->
    try {
        attributes[ad.qualifier] = describe(modelService.getAttributeValue(item, ad.qualifier))
    } catch (Exception e) {
        attributes[ad.qualifier] = "<unreadable: ${e.class.simpleName}>".toString()
    }
}
return JsonOutput.toJson([pk: item.pk.toString(), type: item.itemtype, attributes: attributes])
