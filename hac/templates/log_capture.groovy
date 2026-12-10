// log_capture: captures log events in memory on this node, for servers without log files (CCv2).
// It adds a Log4j2 appender ("hycliCapture") to the root logger and to every non-additive
// logger, so each event is seen exactly once. The appender keeps a ring buffer bounded in
// characters, and switches itself off (dropping its buffer) when nobody reads it for ttlSeconds.
// Params:
//   action       "read" (default; starts the capture when needed), "status" or "stop"
//   cursors      read: {host: sequence number} from earlier reads (each node has its own buffer).
//                Empty: the last `max` events. Following, on a node not listed yet: only new events.
//   max          read: most events returned (required for read, 1..5000)
//   ttlSeconds   idle time before the capture switches off (60..86400, default 900)
//   bufferChars  buffer size in characters (65536..67108864, default 8388608)
//   hideOwn      read: hide the audit line HAC logs for this very request (default true)
// Returns: for read: {"node": 0, "host": "...", "started": false, "startedAt": "...",
//   "events": [{"seq": 12, "time": "2026-12-09T21:57:00.985Z", "level": "WARN",
//     "logger": "de.hybris...", "thread": "hybrisHTTP26", "message": "..."}],
//   "first": 3, "last": 12, "dropped": 0, "more": false, "ttlSeconds": 900}
//   for status: {"node": 0, "host": "...", "active": true, "events": 10, "chars": 1234,
//   "startedAt": "...", "lastReadAt": "...", "ttlSeconds": 900}
//   for stop: {"node": 0, "host": "...", "stopped": true}
import de.hybris.platform.core.Registry
import groovy.json.JsonOutput
import org.apache.logging.log4j.LogManager
import org.apache.logging.log4j.core.LogEvent
import org.apache.logging.log4j.core.appender.AbstractAppender
import org.apache.logging.log4j.core.config.Property

final String NAME = 'hycliCapture'
// Bump when the appender class changes: an older appender is replaced, not reused.
final int VERSION = 1
final int EVENT_CHARS_MAX = 16 * 1024
final int STACK_LINES_MAX = 40

class HycliCaptureAppender extends AbstractAppender {
    final int version
    final long charsMax
    final int eventCharsMax
    final int stackLinesMax
    final long ttlMillis
    final long startedMillis = System.currentTimeMillis()
    volatile long lastReadMillis = System.currentTimeMillis()
    volatile boolean expired = false
    private final ArrayDeque<Map> events = new ArrayDeque<>()
    private long nextSeq = 1
    private long chars = 0

    HycliCaptureAppender(String name, int version, long charsMax, int eventCharsMax,
                         int stackLinesMax, long ttlMillis) {
        super(name, null, null, true, Property.EMPTY_ARRAY)
        this.version = version
        this.charsMax = charsMax
        this.eventCharsMax = eventCharsMax
        this.stackLinesMax = stackLinesMax
        this.ttlMillis = ttlMillis
    }

    @Override
    void append(LogEvent event) {
        if (expired) return
        if (System.currentTimeMillis() - lastReadMillis > ttlMillis) {
            expire()
            return
        }
        String message = event.message?.formattedMessage ?: ''
        if (event.thrown != null) {
            def writer = new StringWriter()
            event.thrown.printStackTrace(new PrintWriter(writer))
            def lines = writer.toString().readLines()
            message += '\n' + lines.take(stackLinesMax).join('\n')
            if (lines.size() > stackLinesMax) message += "\n\t... ${lines.size() - stackLinesMax} more lines"
        }
        if (message.length() > eventCharsMax) message = message.substring(0, eventCharsMax) + ' ...[cut]'
        def entry = [time   : event.instant.epochMillisecond,
                     level  : event.level.name(),
                     logger : event.loggerName ?: '',
                     thread : event.threadName ?: '',
                     message: message]
        long size = message.length() + entry.logger.length() + entry.thread.length() + 64
        synchronized (this) {
            entry.seq = nextSeq++
            entry.size = size
            events.addLast(entry)
            chars += size
            while (chars > charsMax && !events.isEmpty()) {
                chars -= events.removeFirst().size
            }
        }
    }

    synchronized void expire() {
        expired = true
        events.clear()
        chars = 0
    }

    synchronized Map read(long since, int max, String hideThread) {
        lastReadMillis = System.currentTimeMillis()
        long first = events.isEmpty() ? nextSeq : events.peekFirst().seq
        long last = nextSeq - 1
        // since: -1 = the last max events, -2 = nothing old (a node first seen while following)
        def selected = since == -1 ? events.toList().takeRight(max) :
            since == -2 ? [] : events.findAll { it.seq > since }.take(max)
        // The audit line HAC writes for this very request would otherwise show up on every poll.
        def shown = selected.findAll {
            !(hideThread && it.thread == hideThread && it.logger.endsWith('AuditableActionHandler') &&
              it.message.contains('script execution started'))
        }
        long through = selected ? selected.last().seq : (since == -2 ? last : Math.max(since, 0L))
        return [events : shown.collect { [seq: it.seq, time: new Date(it.time).toInstant().toString(),
                                          level: it.level, logger: it.logger, thread: it.thread,
                                          message: it.message] },
                first  : first,
                last   : last,
                next   : through,
                dropped: since >= 0 && since + 1 < first ? first - since - 1 : 0,
                more   : through < last]
    }

    synchronized Map status() {
        return [events: events.size(), chars: chars]
    }
}

def action = params.action ?: 'read'
if (!(action in ['read', 'status', 'stop'])) {
    throw new IllegalArgumentException("action must be read, status or stop, got ${action}")
}
def number = { key, long low, long high, Long fallback ->
    def value = params[key]
    if (value == null) {
        if (fallback == null) throw new IllegalArgumentException("${key} is required")
        return fallback
    }
    if (!(value instanceof Number) || value < low || value > high) {
        throw new IllegalArgumentException("${key} must be a number between ${low} and ${high}")
    }
    return value as long
}

def context = LogManager.getContext(false)
def config = context.configuration
def targets = [config.rootLogger] + config.loggers.values().findAll { !it.additive }
def node = [node: Registry.clusterID, host: InetAddress.localHost.hostName]
def iso = { long millis -> new Date(millis).toInstant().toString() }

def detach = {
    def old = config.rootLogger.appenders[NAME]
    ([config.rootLogger] + config.loggers.values()).each { it.removeAppender(NAME) }
    context.updateLoggers()
    old?.stop()
    return old != null
}

def current = config.rootLogger.appenders[NAME]
// An appender from an older template version, or one that expired, is not reused.
if (current != null && (!current.respondsTo('read') || current.version != VERSION || current.expired)) {
    detach()
    current = null
}

if (action == 'stop') {
    return JsonOutput.toJson(node + [stopped: detach()])
}
if (action == 'status') {
    if (current == null) return JsonOutput.toJson(node + [active: false])
    return JsonOutput.toJson(node + current.status() + [active: true, startedAt: iso(current.startedMillis),
        lastReadAt: iso(current.lastReadMillis), ttlSeconds: current.ttlMillis.intdiv(1000)])
}

def cursors = params.cursors ?: [:]
if (!(cursors instanceof Map) || cursors.size() > 64 ||
    cursors.values().any { !(it instanceof Number) || it < 0 }) {
    throw new IllegalArgumentException('cursors must map at most 64 hosts to non-negative numbers')
}
long since = cursors.isEmpty() ? -1 : (cursors[node.host] != null ? cursors[node.host] as long : -2)
int max = number('max', 1, 5000, null) as int
long ttlSeconds = number('ttlSeconds', 60, 86400, 900)
long bufferChars = number('bufferChars', 65536, 64L * 1024 * 1024, 8L * 1024 * 1024)

boolean started = false
if (current == null) {
    current = new HycliCaptureAppender(NAME, VERSION, bufferChars, EVENT_CHARS_MAX, STACK_LINES_MAX,
                                       ttlSeconds * 1000)
    current.start()
    started = true
}
// Attach to every target that lacks it: a logger made non-additive since the start, or a
// configuration reloaded by Log4j, would otherwise stop reaching the buffer.
boolean attached = false
targets.each { target ->
    if (!target.appenders.containsKey(NAME)) {
        target.addAppender(current, null, null)
        attached = true
    }
}
if (attached) context.updateLoggers()

def hideThread = params.hideOwn == false ? null : Thread.currentThread().name
def result = current.read(started ? -1 : since, max, hideThread)
return JsonOutput.toJson(node + result + [started: started, startedAt: iso(current.startedMillis),
                                          ttlSeconds: current.ttlMillis.intdiv(1000)])
