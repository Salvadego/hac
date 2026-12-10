// cronjob_run: starts a cronjob asynchronously. Run it with commit on.
// Params:
//   code  cronjob code (required)
// Returns: {"code": "...", "started": true}
import groovy.json.JsonOutput

if (!(params.code instanceof String) || !params.code) {
    throw new IllegalArgumentException('code is required')
}
def cronJob = cronJobService.getCronJob(params.code)
if (cronJobService.isRunning(cronJob)) {
    throw new IllegalStateException("cronjob ${params.code} is already running")
}
cronJobService.performCronJob(cronJob, false)
return JsonOutput.toJson([code: cronJob.code, started: true])
