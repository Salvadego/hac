// loggers: lists the configured log4j loggers with their effective level.
// Params:
//   prefix logger name prefix (optional)
// Returns: {"loggers": [{"name": "...", "level": "INFO", "parent": "root"}, ...]}
import de.hybris.platform.hac.facade.HacLog4JFacade
import groovy.json.JsonOutput

def prefix = params.prefix ?: ''
def loggers = (hacLog4JFacade as HacLog4JFacade).getLoggers()
    .findAll { it.name.startsWith(prefix) }
    .sort { it.name }
    .collect { [name: it.name, level: "${it.effectiveLevel}".toString(), parent: it.parentName] }
return JsonOutput.toJson([loggers: loggers])
