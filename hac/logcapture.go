package hac

import (
	"context"
	"fmt"
	"time"
)

// Bounds of the in-memory log capture, mirrored by the log_capture template.
const (
	captureTTLMin           = time.Minute
	captureTTLMax           = 24 * time.Hour
	captureTTLDefault       = 15 * time.Minute
	captureBufferCharsMin   = 64 * 1024
	captureBufferCharsMax   = 64 * 1024 * 1024
	captureEventsPerReadMax = 5_000
	captureHostsMax         = 64
)

// LogCaptureRequest reads log events captured in memory on the node that
// answers. The first read starts the capture: a Log4j2 appender with a bounded
// buffer that switches itself off after TTL without reads. This works on any
// server, including CCv2 where no log files exist, but only sees events
// logged after the capture started.
type LogCaptureRequest struct {
	// Cursors maps each host read so far to its LogCapture.Next: on a cluster,
	// successive requests can reach different nodes, each with its own buffer.
	// Empty returns the last Max events; while following (non-empty), a host not
	// listed yet returns only events that arrive from now on.
	Cursors map[string]int64
	// Max is the most events returned (1..5000).
	Max int
	// TTL is how long the capture lives without reads: 0 means 15m, 1m..24h.
	// It only applies when this read starts the capture.
	TTL time.Duration
	// BufferChars bounds the buffer: 0 means 8 Mi characters, 64 Ki..64 Mi. It
	// only applies when this read starts the capture.
	BufferChars int
	// ShowOwn keeps the audit line HAC logs for this very request.
	ShowOwn bool
}

// LogEvent is one captured log event.
type LogEvent struct {
	Seq     int64  `json:"seq"`
	Time    string `json:"time"`
	Level   string `json:"level"`
	Logger  string `json:"logger"`
	Thread  string `json:"thread"`
	Message string `json:"message"`
}

// LogCapture is the answer to a capture read.
type LogCapture struct {
	// Node and Host identify the cluster node that answered: the capture and its
	// buffer exist on that node only.
	Node int    `json:"node"`
	Host string `json:"host"`
	// Started is true when this read started the capture: no earlier events exist.
	Started   bool       `json:"started"`
	StartedAt string     `json:"startedAt"`
	Events    []LogEvent `json:"events"`
	// First and Last are the oldest and newest sequence numbers in the buffer.
	First int64 `json:"first"`
	Last  int64 `json:"last"`
	// Next goes into the next request's Cursors[Host].
	Next int64 `json:"next"`
	// Dropped counts events lost since the previous read because the buffer was
	// full: read more often or start the capture with a larger buffer.
	Dropped int64 `json:"dropped"`
	// More is true when events after Next are already buffered.
	More       bool `json:"more"`
	TTLSeconds int  `json:"ttlSeconds"`
}

// LogCaptureStatus describes the capture on the node that answered.
type LogCaptureStatus struct {
	Node       int    `json:"node"`
	Host       string `json:"host"`
	Active     bool   `json:"active"`
	Events     int    `json:"events"`
	Chars      int64  `json:"chars"`
	StartedAt  string `json:"startedAt"`
	LastReadAt string `json:"lastReadAt"`
	TTLSeconds int    `json:"ttlSeconds"`
}

// Capture reads captured log events, starting the capture when needed.
func (s *LogService) Capture(ctx context.Context, req LogCaptureRequest) (*LogCapture, error) {
	if req.Max < 1 || req.Max > captureEventsPerReadMax {
		return nil, fmt.Errorf("max must be between 1 and %d, got %d", captureEventsPerReadMax,
			req.Max)
	}
	if len(req.Cursors) > captureHostsMax {
		return nil, fmt.Errorf("at most %d hosts can be followed, got %d", captureHostsMax,
			len(req.Cursors))
	}
	for host, cursor := range req.Cursors {
		if cursor < 0 {
			return nil, fmt.Errorf("cursor of %s must not be negative, got %d", host, cursor)
		}
	}
	ttl := req.TTL
	if ttl == 0 {
		ttl = captureTTLDefault
	}
	if ttl < captureTTLMin || ttl > captureTTLMax {
		return nil, fmt.Errorf("ttl must be between %s and %s, got %s", captureTTLMin,
			captureTTLMax, ttl)
	}
	buffer := req.BufferChars
	if buffer == 0 {
		buffer = 8 * 1024 * 1024
	}
	if buffer < captureBufferCharsMin || buffer > captureBufferCharsMax {
		return nil, fmt.Errorf("buffer must be between %d and %d characters, got %d",
			captureBufferCharsMin, captureBufferCharsMax, buffer)
	}

	cursors := req.Cursors
	if cursors == nil {
		cursors = map[string]int64{}
	}
	params := map[string]any{"action": "read", "cursors": cursors, "max": req.Max,
		"ttlSeconds": int64(ttl / time.Second), "bufferChars": buffer, "hideOwn": !req.ShowOwn}
	var out LogCapture
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "log_capture", Params: params},
		&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CaptureStatus reports whether a capture runs on the node that answers.
func (s *LogService) CaptureStatus(ctx context.Context) (*LogCaptureStatus, error) {
	var out LogCaptureStatus
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "log_capture",
		Params: map[string]any{"action": "status"}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CaptureStop removes the capture from the node that answers. stopped is false
// when none was running.
func (s *LogService) CaptureStop(ctx context.Context) (stopped bool, err error) {
	var out struct {
		Stopped bool `json:"stopped"`
	}
	if _, err := s.client.Templates.Run(ctx, TemplateRun{Name: "log_capture",
		Params: map[string]any{"action": "stop"}}, &out); err != nil {
		return false, err
	}
	return out.Stopped, nil
}
