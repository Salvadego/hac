// cronjob_logs: the last lines of a cronjob's newest log file, or of its database logs.
// Params:
//   code   cronjob code (required)
//   lines  number of lines returned (required, 1..5000)
// Returns: {"code": "...", "source": "logfile" | "joblogs" | "none", "lines": ["..."],
//           "truncated": false, "note": null}
import groovy.json.JsonOutput

final long BYTES_MAX = 1024 * 1024
final long READ_MAX = 256L * 1024 * 1024

if (!(params.code instanceof String) || !params.code) {
    throw new IllegalArgumentException('code is required')
}
if (!(params.lines instanceof Number) || params.lines < 1 || params.lines > 5000) {
    throw new IllegalArgumentException('lines must be between 1 and 5000')
}
int linesMax = params.lines as int
def cronJob = cronJobService.getCronJob(params.code)

// Streams input and keeps only its last BYTES_MAX bytes. Stops after READ_MAX bytes, so a
// huge (or maliciously compressed) log cannot exhaust memory or time.
def tailOf = { InputStream input ->
    def buffer = new ByteArrayOutputStream()
    byte[] chunk = new byte[64 * 1024]
    long total = 0
    int n
    while ((n = input.read(chunk)) != -1 && total < READ_MAX) {
        total += n
        buffer.write(chunk, 0, n)
        if (buffer.size() > 2 * BYTES_MAX) {
            byte[] kept = buffer.toByteArray()
            buffer = new ByteArrayOutputStream()
            buffer.write(kept, kept.length - (int) BYTES_MAX, (int) BYTES_MAX)
        }
    }
    byte[] all = buffer.toByteArray()
    boolean cut = total > all.length || all.length > BYTES_MAX
    if (all.length > BYTES_MAX) all = Arrays.copyOfRange(all, all.length - (int) BYTES_MAX, all.length)
    return [text: new String(all, 'UTF-8'), cut: cut]
}

// Cronjob log files are usually zips holding one text file. A log file whose data is gone from
// the media storage is skipped, with the reason in "note".
def note = null
def logFile = (cronJob.logFiles ?: []).max { it.creationtime }
if (logFile != null) {
    def tail = null
    try {
        tail = mediaService.getStreamFromMedia(logFile).withCloseable { stream ->
            boolean zipped = (logFile.realFileName ?: logFile.code ?: '').endsWith('.zip') ||
                logFile.mime == 'application/zip'
            if (!zipped) return tailOf(stream)
            def zip = new java.util.zip.ZipInputStream(stream)
            return zip.nextEntry == null ? [text: '', cut: false] : tailOf(zip)
        }
    } catch (Exception e) {
        note = "log file ${logFile.code} unreadable: ${e.message}".toString()
    }
    if (tail != null) {
        def lines = tail.text.readLines()
        if (tail.cut && lines) lines = lines.drop(1) // the first line is cut in half
        return JsonOutput.toJson([code: cronJob.code, source: 'logfile',
                                  lines: lines.takeRight(linesMax),
                                  truncated: tail.cut || lines.size() > linesMax, note: note])
    }
}

def logs = (cronJob.logs ?: []).sort { it.creationtime }
if (logs) {
    def lines = logs.takeRight(linesMax).collect {
        "${it.creationtime?.toInstant()} ${it.level?.code ?: ''} ${it.message ?: ''}".toString()
    }
    return JsonOutput.toJson([code: cronJob.code, source: 'joblogs', lines: lines,
                              truncated: logs.size() > linesMax, note: note])
}
return JsonOutput.toJson([code: cronJob.code, source: 'none', lines: [], truncated: false,
                          note: note])
