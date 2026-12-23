#ifndef DM_FSEVENTS_DARWIN_H
#define DM_FSEVENTS_DARWIN_H

#include <stddef.h>
#include <stdint.h>

// dm_stream is one running FSEvents stream and the serial queue its callbacks run on.
typedef struct dm_stream dm_stream;

// dm_stream_start watches the tree at path for file-level events and reports each batch to the Go function
// dmFSEventsCallback with id. It returns NULL when the stream cannot start.
dm_stream *dm_stream_start(const char *path, uintptr_t id, double latency);

// dm_stream_stop stops the stream and returns once no callback is running or will run again.
void dm_stream_stop(dm_stream *s);

#endif
