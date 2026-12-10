// log_files: lists *.log files under HYBRIS_LOG_DIR, newest first (junit output is skipped).
// Params:
//   limit  maximum number of files returned (required, > 0)
// Returns: {"dir": "/opt/hybris/log", "files": [{"path": "tomcat/console-20261209.log",
//           "size": 5120179, "modified": "2026-12-09T20:00:00Z"}], "truncated": false}
import de.hybris.platform.util.Config
import groovy.json.JsonOutput
import java.nio.file.Files

final int DEPTH_MAX = 5

if (!(params.limit instanceof Number) || params.limit <= 0) {
    throw new IllegalArgumentException('limit must be a positive number')
}
def base = new File(Config.getParameter('HYBRIS_LOG_DIR')).canonicalFile
def files = []
Files.walk(base.toPath(), DEPTH_MAX).withCloseable { paths ->
    paths.filter { Files.isRegularFile(it) }.forEach { path ->
        def relative = base.toPath().relativize(path).toString()
        if (relative.startsWith('junit') || !(relative ==~ /.*\.log(\.\d+)?/)) return
        files << [path: relative, size: Files.size(path),
                  modified: Files.getLastModifiedTime(path).toInstant().toString()]
    }
}
files = files.sort { a, b -> b.modified <=> a.modified ?: a.path <=> b.path }
return JsonOutput.toJson([dir: base.path, files: files.take(params.limit as int),
                          truncated: files.size() > params.limit])
