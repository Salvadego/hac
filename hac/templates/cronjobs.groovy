// cronjobs: lists cronjobs with their state, sorted by code.
// Params:
//   code    code substring, case-insensitive (optional)
//   status  CronJobStatus code, e.g. "RUNNING" (optional)
//   limit   maximum number of cronjobs returned (required, > 0)
// Returns: {"cronjobs": [{"code": "...", "job": "...", "status": "FINISHED", "result": "SUCCESS",
//           "active": true, "startTime": "2026-12-09T10:00:00Z", "endTime": "...",
//           "nodeID": 0, "triggers": ["0 0 * * * ?"]}], "truncated": false}
import groovy.json.JsonOutput

if (!(params.limit instanceof Number) || params.limit <= 0) {
    throw new IllegalArgumentException('limit must be a positive number')
}
def code = (params.code ?: '').toLowerCase()
def status = params.status ? params.status.toUpperCase() : null
def safe = { Closure c -> try { c() } catch (Exception ignored) { null } }

def all = flexibleSearchService.search('SELECT {pk} FROM {CronJob} ORDER BY {code}').result
    .findAll { (!code || it.code.toLowerCase().contains(code)) &&
               (!status || it.status?.code == status) }

def cronjobs = all.take(params.limit as int).collect {
    [code     : it.code,
     job      : safe { it.job?.code },
     status   : it.status?.code,
     result   : it.result?.code,
     active   : it.active == Boolean.TRUE,
     startTime: it.startTime?.toInstant()?.toString(),
     endTime  : it.endTime?.toInstant()?.toString(),
     nodeID   : it.nodeID,
     triggers : (safe { it.triggers*.cronExpression } ?: []).findAll { it }]
}
return JsonOutput.toJson([cronjobs: cronjobs, truncated: all.size() > params.limit])
