#include "fsevents_darwin.h"

#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdlib.h>

extern void dmFSEventsCallback(uintptr_t id, size_t n, char **paths, uint32_t *flags);

struct dm_stream {
	FSEventStreamRef stream;
	dispatch_queue_t queue;
};

static void dm_callback(ConstFSEventStreamRef stream, void *info, size_t n, void *paths,
	const FSEventStreamEventFlags flags[], const FSEventStreamEventId ids[]) {
	(void)stream;
	(void)ids;
	dmFSEventsCallback((uintptr_t)info, n, (char **)paths, (uint32_t *)flags);
}

static void dm_drain(void *unused) { (void)unused; }

dm_stream *dm_stream_start(const char *path, uintptr_t id, double latency) {
	CFStringRef root = CFStringCreateWithCString(NULL, path, kCFStringEncodingUTF8);
	if (root == NULL) {
		return NULL;
	}
	CFArrayRef roots = CFArrayCreate(NULL, (const void **)&root, 1, &kCFTypeArrayCallBacks);
	CFRelease(root);
	if (roots == NULL) {
		return NULL;
	}
	FSEventStreamContext context = {0, (void *)id, NULL, NULL, NULL};
	FSEventStreamRef stream = FSEventStreamCreate(NULL, dm_callback, &context, roots, kFSEventStreamEventIdSinceNow,
		latency, kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagWatchRoot);
	CFRelease(roots);
	if (stream == NULL) {
		return NULL;
	}
	dm_stream *s = calloc(1, sizeof(dm_stream));
	if (s == NULL) {
		FSEventStreamRelease(stream);
		return NULL;
	}
	s->stream = stream;
	s->queue = dispatch_queue_create("daddy-menu.fsevents", DISPATCH_QUEUE_SERIAL);
	FSEventStreamSetDispatchQueue(stream, s->queue);
	if (!FSEventStreamStart(stream)) {
		FSEventStreamInvalidate(stream);
		FSEventStreamRelease(stream);
		dispatch_release(s->queue);
		free(s);
		return NULL;
	}
	return s;
}

void dm_stream_stop(dm_stream *s) {
	FSEventStreamStop(s->stream);
	FSEventStreamInvalidate(s->stream);
	// The queue is serial, so once this empty block has run no callback is left behind it.
	dispatch_sync_f(s->queue, NULL, dm_drain);
	FSEventStreamRelease(s->stream);
	dispatch_release(s->queue);
	free(s);
}
