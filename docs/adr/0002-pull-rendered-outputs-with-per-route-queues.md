# ADR 0002: Pull-rendered outputs with a queue per route

Status: accepted (Stage 1)

## Context

Audio devices consume audio on their own clocks, usually by invoking a
callback that must fill a buffer before a deadline. Producers (capture
sessions, SDK users) write on different schedules. A stream may play on
several devices at once, and one device may stall or disappear while the
others keep playing.

## Decision

- **Outputs are pulled.** `Output.Render(dst)` mixes everything routed to the
  output into a caller-provided buffer. Platform backends call it from their
  device callbacks. Applications that already own an audio device can call it
  from their own callback, without Sona opening any device.
- **One bounded SPSC queue per route.** `Stream.Write` copies into each
  route's ring, and each output drains only its own rings. A stalled or
  removed device cannot block the stream's other routes.
- **Never block, always count.** Full queues drop the excess (overrun), and
  empty queues render silence (underrun). Both are counted per route.
- **Copy-on-write topology.** Routing changes build new immutable route
  slices and publish them atomically. Write and Render read snapshots without
  locks.

## Alternatives considered

- *One queue per stream with a read cursor per output.* This writes the data
  once, but the slowest output limits how much can be written, so one stalled
  device causes overruns on every other device.
- *Push model, where the engine runs its own mixing clock.* This would need
  the engine to own timing. It also adds a buffering stage between the engine
  clock and each device clock, which costs latency and still needs drift
  correction per device.

## Consequences

- Write costs O(routes) copies. At 256 stereo frames that is about 2 KB per
  route per block, which is negligible.
- Latency per route is bounded by the queue capacity and observable through
  `RouteStats.BufferedFrames`.
- Drift correction will act per route on queue fill level, which this layout
  makes straightforward.
