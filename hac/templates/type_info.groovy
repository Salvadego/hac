// type_info: describes one type: its place in the hierarchy, deployment and attributes.
// Params:
//   code  type code, e.g. "Product" (required)
// Returns: {"code": "Product", "kind": "ComposedType", "supertype": "GenericItem",
//           "abstract": false, "table": "products", "jaloclass": "...", "subtypes": ["..."],
//           "values": ["..."] (enums only),
//           "attributes": [{"qualifier": "code", "type": "java.lang.String", "declaredIn": "Product",
//             "elementType": null (collections and maps: the type they hold),
//             "unique": true, "optional": false, "localized": false, "readable": true,
//             "writable": true, "initial": false, "partOf": false,
//             "persistence": "property" | "relation" | "dynamic" | "jalo",
//             "column": "p_code"}]}
import groovy.json.JsonOutput

if (!(params.code instanceof String) || !params.code) {
    throw new IllegalArgumentException('code is required')
}

// Some getters throw for types that do not support them (e.g. table on a relation).
def safe = { Closure c -> try { c() } catch (Exception ignored) { null } }

// relation: stored in a link table or the other side; dynamic: computed by an attribute handler;
// property: a column of the type's table; jalo: anything else (computed in jalo code).
def persistence = { ad ->
    if (ad instanceof de.hybris.platform.core.model.type.RelationDescriptorModel) return 'relation'
    if (ad.attributeHandler) return 'dynamic'
    if (ad.databaseColumn) return 'property'
    return 'jalo'
}

// For collections and maps, the type of what they hold: what a reader wants to open next.
def elementType = { attributeType ->
    if (attributeType instanceof de.hybris.platform.core.model.type.CollectionTypeModel) {
        return attributeType.elementType?.code
    }
    if (attributeType instanceof de.hybris.platform.core.model.type.MapTypeModel) {
        return attributeType.returntype?.code
    }
    return null
}

def type = typeService.getComposedTypeForCode(params.code)
def attributes = typeService.getAttributeDescriptorsForType(type).sort { it.qualifier }.collect { ad ->
    [qualifier  : ad.qualifier,
     type       : safe { ad.attributeType?.code },
     elementType: safe { elementType(ad.attributeType) },
     declaredIn : safe { ad.declaringEnclosingType?.code },
     unique     : ad.unique == Boolean.TRUE,
     optional   : ad.optional == Boolean.TRUE,
     localized  : ad.localized == Boolean.TRUE,
     readable   : ad.readable == Boolean.TRUE,
     writable   : ad.writable == Boolean.TRUE,
     initial    : ad.initial == Boolean.TRUE,
     partOf     : ad.partOf == Boolean.TRUE,
     persistence: persistence(ad),
     column     : safe { ad.databaseColumn }]
}

def info = [code      : type.code,
            kind      : type.itemtype,
            supertype : type.superType?.code,
            abstract  : type.abstract == Boolean.TRUE,
            table     : safe { type.table },
            jaloclass : safe { type.jaloclass?.name },
            subtypes  : (safe { type.subtypes*.code } ?: []).sort(),
            attributes: attributes]
if (type.itemtype == 'EnumerationMetaType') {
    info.values = safe { enumerationService.getEnumerationValues(type.code)*.code } ?: []
}
return JsonOutput.toJson(info)
