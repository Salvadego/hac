// log_tail: reads the end of a log file under HYBRIS_LOG_DIR, or what was added since an offset.
// Params:
//   file    path relative to HYBRIS_LOG_DIR (optional; default: the newest tomcat/console-*.log)
//   lines   number of lines returned when no offset is given (required, 1..5000)
//   offset  byte offset returned by the previous call, to follow the file (optional)
// At most 1 MiB is read per call; call again with the returned offset to read the rest.
// Returns: {"file": "tomcat/console-20261209.log", "size": 5120179, "offset": 5120179,
//           "lines": ["..."], "reset": false, "more": false}
// reset is true when the file shrank (rotated or truncated) and reading restarted at its end.
import de.hybris.platform.util.Config
import groovy.json.JsonOutput

final long BYTES_MAX = 1024 * 1024

if (!(params.lines instanceof Number) || params.lines < 1 || params.lines > 5000) {
    throw new IllegalArgumentException('lines must be between 1 and 5000')
}
if (params.offset != null && (!(params.offset instanceof Number) || params.offset < 0)) {
    throw new IllegalArgumentException('offset must be a non-negative number')
}

def base = new File(Config.getParameter('HYBRIS_LOG_DIR')).canonicalFile
def file
if (params.file) {
    file = new File(base, params.file as String).canonicalFile
    // canonicalFile resolves ".." and links, so this keeps reads inside the log directory.
    if (!file.path.startsWith(base.path + File.separator)) {
        throw new IllegalArgumentException("file must be inside ${base.path}")
    }
} else {
    def consoles = (new File(base, 'tomcat').listFiles() ?: [] as File[])
        .findAll { it.isFile() && it.name ==~ /console.*\.log/ }
    file = consoles.max { it.lastModified() }
    if (file == null) throw new IllegalStateException("no tomcat/console-*.log in ${base.path}")
}
if (!file.isFile()) throw new IllegalArgumentException("not a file: ${params.file}")

long size = file.length()
boolean following = params.offset != null && params.offset <= size
boolean reset = params.offset != null && params.offset > size
long start = following ? (params.offset as long) : Math.max(0L, size - BYTES_MAX)
int count = (int) Math.min(size - start, BYTES_MAX)

byte[] bytes = new byte[count]
new RandomAccessFile(file, 'r').withCloseable { raf ->
    raf.seek(start)
    raf.readFully(bytes)
}
// Only hand out whole lines: the offset stops after the last newline read.
int end = count
while (end > 0 && bytes[end - 1] != (byte) '\n') end--
if (!following && end == 0) end = count // a single unterminated line at the end of the file
def lines = new String(bytes, 0, end, 'UTF-8').readLines()
if (!following && start > 0 && lines) lines = lines.drop(1) // the first line is cut in half
if (!following) lines = lines.takeRight(params.lines as int)

return JsonOutput.toJson([file: base.toPath().relativize(file.toPath()).toString(), size: size,
                          offset: start + end, lines: lines, reset: reset,
                          more: start + end < size && following])
