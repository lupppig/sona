// Package sona is an embeddable audio routing engine.
//
// An Engine connects audio streams to outputs. Producers write interleaved
// float32 (or int16) PCM into a Stream; each Stream can be routed to any
// number of Outputs with its own volume and mute, both per stream and per
// route. An Output mixes everything routed to it when its Render method is
// called, typically from an audio device callback.
//
// # Integrating with an existing audio stack
//
// Sona does not need to own your audio device. Register an Output with
// Engine.AddOutput and call Output.Render from whatever callback your
// application already has (PortAudio, miniaudio, oto, a WASAPI or Core
// Audio render thread, or an offline file writer). Platform backends that
// ship with Sona drive Outputs the same way.
//
// # Concurrency
//
// All Engine, Stream and Output methods are safe for concurrent use. The
// engine is split into three independent paths that never wait on each
// other:
//
//   - Control: opening and closing streams, adding outputs, routing, volume.
//     These take an engine-wide mutex and may allocate.
//   - Produce: Stream.Write. Writers to the same stream are serialized with
//     each other but never with Render or control calls.
//   - Render: Output.Render. It does not allocate or block on producers or
//     on control calls, so it can run on a real-time audio thread. Concurrent
//     Render calls on the same Output are serialized; normally only the
//     device callback calls it.
//
// Each route has a bounded queue (Config.BufferFrames). When a producer
// writes faster than an output renders, frames that don't fit are dropped
// and counted as an overrun. When an output renders faster than the producer
// writes, the missing frames are rendered as silence and counted as an
// underrun. Both are visible in Engine.Stats.
package sona
