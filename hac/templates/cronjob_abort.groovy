// cronjob_abort: asks a running cronjob to stop. Run it with commit on.
// The job stops at its next abort check, so it can keep running for a while.
// Params:
//   code  cronjob code (required)
// Returns: {"code": "...", "abortRequested": true}
import groovy.json.JsonOutput

if (!(params.code instanceof String) || !params.code) {
    throw new IllegalArgumentException('code is required')
}
def cronJob = cronJobService.getCronJob(params.code)
if (!cronJobService.isRunning(cronJob)) {
    throw new IllegalStateException("cronjob ${params.code} is not running")
}
if (!cronJobService.isAbortable(cronJob)) {
    throw new IllegalStateException("cronjob ${params.code} cannot be aborted")
}
cronJobService.requestAbortCronJob(cronJob)
return JsonOutput.toJson([code: cronJob.code, abortRequested: true])
