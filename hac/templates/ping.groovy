// ping: checks that scripting works and reports basic platform facts.
// Params: none.
// Returns: {"ok": true, "tenant": "...", "clusterNodeId": 0, "buildVersion": "..."}
import de.hybris.platform.core.Registry
import de.hybris.platform.util.Config
import groovy.json.JsonOutput

def tenant = Registry.currentTenant
return JsonOutput.toJson([
    ok           : true,
    tenant       : tenant.tenantID,
    clusterNodeId: Registry.clusterID,
    buildVersion : Config.getParameter('build.version'),
])
