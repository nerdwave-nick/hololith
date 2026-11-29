# hololith architecture (v0.3)

> **Requirements authority:** the shared specification is the description of lit project
> `feat/hololith` (revision 3, 2026-11-29). This document is the design rationale behind it.

## Decisions (Nick, 2026-11-29; decision tickets in lit `feat/hololith`, all closed)

| Topic | Decision |
|---|---|
| Language | **Go** for now; a hybrid (native core behind a C ABI) stays open |
| Toolkit scope | **Accessible desktop controls** tier (§7); renderer importable on its own |
| UI-code reload | **Restart with serialized state**; themes, shaders, fonts reload live |
| macOS | **macOS 14+**; first probe Metal on GitHub Actions macOS runners, then decide (CI vs cloud Mac vs defer). No local macOS VMs (licence; no Metal without GPU passthrough) |
| Custom shaders | **Graphics + compute** (vertex/fragment, meshes, multipass, compute/storage), Vulkan-semantics GLSL → SPIR-V → MSL; **trusted sources only** (apps, local themes) |
| Text | **Keep and extend the Go shaper** (no HarfBuzz linked; HarfBuzz is the offline reference oracle); FreeType raster on Linux, **Core Text on macOS** |
| Native code | **Own C/ObjC allowed; per-backend command executor from the start** (one cgo crossing per frame) plus the macOS ObjC bridge |
| GPU backends | **Vulkan + Metal only; OpenGL dropped.** Vulkan first. The imported GLES renderer is the frozen pixel reference until Vulkan matches it, then removed |
| Wayland | **Pure-Go wire + own dmabuf presentation** (no libwayland, no WSI), with a required **wl_shm fallback**: render with Vulkan (hardware, Venus or lavapipe) and copy into shared memory when the compositor won't take our dmabufs (VMs, pixman compositors). Degraded mode, reported. VM matrix: passthrough, Venus, GL-only VMs, no 3D |
| Performance gates | **Input latency and frame tails**, with the proposed comparison rule (§8); idle cost and memory reported, not gated |
| Accessibility | All four flows eventually (launcher, notifications, chat composer, terminal); **low priority, moved to the back**; own AT-SPI/D-Bus and NSAccessibility. The semantics contract stays in the element API from the start |

The sections below are the v0.1 proposal. Where a decision above differs (OpenGL, HarfBuzz,
the GLES-first order, desktop GL), the decision wins. §§3, 4, 9 and 10 are **historical in the
parts that prescribe GLES/ESSL, runtime HarfBuzz, three backends or undecided scope**. v0.3 adds
§11 (contracts) and §12 (review 17: proposed order and open points), from astra's challenge
`nerdwave-uid/research/consult/codex-answer-17.md`.

Status: proposal, 2026-11-29. Not yet decided; the open questions are decision tickets in the lit
project `feat/hololith`. Merged from two independent designs:
- Claude: `nerdwave-uid/design/drafts/claude-hololith-arch-v1.md`;
- astra: `nerdwave-uid/research/consult/codex-answer-16.md`.

Requirements: the `feat/hololith` project description. Starting point: logis's renderer under
`internal/` (`PROVENANCE.md`).

## 1. Two products, one boundary

- **Renderer**:
  - native windows, the GPU, text, and an ordered drawing of primitives;
  - usable on its own (a terminal grid, a launcher panel), headless for tests;
  - optimized hard because it is narrow;
  - no widgets, layout or app state.
- **Toolkit** (on top, optional):
  - element identity, layout, event routing, focus, controls, text editing, virtualization;
  - a semantic tree for accessibility, theming.

  Apps can skip it, or implement its semantics contract themselves: a terminal view must not
  allocate a widget per cell.

| Part | Owns |
|---|---|
| `app`, `window` + platform adapters | the native event loop, window roles (toplevel, layer, popup), outputs, seat/focus, input, clipboard/DnD, IME, activation, per-surface frame opportunities. A process may stay alive with zero mapped windows (warm, as logis needs). |
| `gpu` (private) | device selection, surfaces/drawables, pipelines, buffers, textures, uploads, command encoding, sync, present, retirement. One device and shared caches per adapter per app. |
| `render` (public) | logical-unit geometry, **ordered** primitives and meshes, clips, transforms, composited layers, user materials, immutable display lists, offscreen targets. Compiles a snapshot to passes and batches. |
| `text`, `font` (public) | font matching and instances, paragraph layout, shaping, clusters, line breaking, caret/hit-test maps, raster recipes. The renderer owns the glyph textures. |
| `ui`, `semantics`, `theme` (toolkit) | identity, layout, events, focus traversal, controls, editors, style resolution, the semantic tree. Platform bridges export it. |

App-specific state stays with the apps:
- logis: picker sessions and its socket;
- notification server: its D-Bus name and IDs;
- multiplexer: PTYs and grids;
- bar: one window per output on one device.

## 2. Performance strategy

- **Record in paint order; retain work at the level that changes.**
  - Callers build a list immediately or reference a frozen one.
  - The toolkit retains keyed subtrees and re-records only invalid ones.
  - A terminal retains row runs and swaps dirty rows.
  - Layout, text shaping, geometry and paint invalidate separately: a colour change reuses line
    breaks and glyph positions.
- **Primitives:**
  - instanced SDF quads: rects, borders, per-corner radii, gradients, analytic shadows;
  - glyph and image quads from atlases;
  - cached tessellated paths;
  - scissor for rectangular clips, mask/stencil for complex ones.
- **Batching:** batch adjacent compatible draws (pipeline, texture page, blend, clip). Add
  GPUI-style overlap-aware reordering only if CPU profiles justify it. Barriers: destination
  reads, masks, effect groups, translucent order.
- **Damage:**
  - track old and new painted bounds through clips and filter radii;
  - reuse command lists independently of pixel damage;
  - partial redraw only with known buffer age and accumulated damage, otherwise full redraw or a
    maintained backing texture (benchmark its bandwidth first);
  - send `damage_buffer` to the compositor.
- **Memory:**
  - per-device, byte-budgeted atlas pages (coverage glyphs, colour glyphs, small images), shared
    by all windows of the process (GPUI keeps one per window);
  - standalone textures for large images;
  - upload rings and transient targets recycled on GPU completion.
- **Go-specific:**
  - typed reusable slices and slabs, packed instances, cached shaped runs;
  - no Go object or cgo call per cell or per glyph;
  - a thin native shim executes a batched command stream where cgo crossings dominate;
  - measure allocations per warm frame, GC assist time and cgo crossings as release metrics.
- **Not now:** GPU path tiling, indirect draws, bindless descriptors and compute culling. Add
  them only against a measured bottleneck.

Why a Go library can compete:
- retained rows and subtrees instead of whole-window rebuilds;
- shared atlases across windows;
- zero idle wake-ups;
- damage-limited redraw.

The language alone predicts no winner; these are hypotheses to measure (§7).

## 3. GPU backends and shaders

- **A private, pass-level GPU interface.** Create resources and pipelines, upload spans, encode
  render (and capability-gated compute) passes, submit, present, query completion. Each pass
  declares reads and writes, formats, load/store, blend, scissor and samples.
  - Vulkan: barriers/layouts, swapchain recreation, device loss.
  - Metal: command buffers, encoders, CAMetalLayer drawables.
  - GLES: FBOs, state caching, EGL swaps.
  - No Go method per GL state change.
- **Order:**
  1. GLES 3 (the existing logis code, the reference and fallback);
  2. Vulkan (primary on Linux);
  3. Metal (macOS).
  Desktop core-profile GL only if a target needs it.
- **Conventions defined once:** texture origin, pixel centers, premultiplied alpha, sRGB/linear,
  readback. The legacy logis colour profile is preserved where goldens need it.
- **Shaders:**
  - one authoring language for built-in and user shaders: **Vulkan-semantics GLSL** with a
    documented resource ABI;
  - pipeline: glslang → SPIR-V → SPIRV-Tools validation → SPIRV-Cross (reflection, MSL, ESSL 3.00);
  - a Go asset tool builds **shader bundles** (stages, entry points, reflection, requirements,
    compiler versions, content hash), so apps don't link the C++ compilers. A separate compiler
    helper handles live editing and hot reload;
  - pipelines are cached by shader, layout, format and driver, and common variants are
    prewarmed;
  - logis's `mainImage` custom-shader interface is kept through an adapter.
- **"Full custom":**
  - user vertex and fragment programs, meshes, textures, uniforms, offscreen and chained passes;
  - compute and storage only where the backend supports it (not GLES 3.0), with a precise
    capability error or the author's fallback;
  - alternatives considered: Slang (if compute/generics dominate), WGSL (if WebGPU becomes
    primary).

## 4. Text

- **Shaping: HarfBuzz via cgo**, one call per run, positioned glyphs copied in bulk. logis's Go
  shaper stays as a migration oracle until parity.
- **Fonts:**
  - fontconfig (Linux) and Core Text (macOS) for matching and fallback;
  - exact face identity, variations and palettes;
  - fallback chosen over whole clusters, re-shaping with joining context.
- **hololith owns** wrapping (UAX #14), bidi visual order, graphemes, carets (including ligature
  carets and RTL affinity) and selection. Explicit maps cover UTF-8, clusters and native offsets
  (Cocoa uses UTF-16).
- **Raster:**
  - FreeType on Linux, a matching Core Text/Core Graphics path on macOS;
  - hinted grayscale by default, fractional pen positions with a few subpixel phases;
  - LCD AA optional for known opaque outputs;
  - colour fonts tested explicitly: CBDT, sbix, COLRv0/v1 (needs a paint-graph renderer),
    SVG-in-OT.
- **Terminal `GridRun` path:**
  - shape contiguous style/direction runs, retain row results, re-shape dirty spans across
    ligature boundaries;
  - procedural box, block, braille, Powerline and sextant glyphs (kitty-style) on shared,
    rounded device-pixel cell edges, so nothing seams at 1.25×;
  - accessible and copyable content stays the original characters.

## 5. Platform integration and pacing

- **Wayland:**
  - one display per app; xdg toplevels and popups; layer-shell only when requested;
  - configure/ack, popup grabs, old-generation callbacks ignored;
  - fractional scale N/120 with viewporter (integer fallback);
  - input and hit-testing in logical units;
  - text-input-v3 transactions, cursor-shape with image fallback, clipboard/primary/DnD,
    xdg-activation tokens from real input serials.
- **Pacing** (measured in `nerdwave-uid/research/results/RESULTS.md` §25):
  - a dirty bit and at most one outstanding frame callback per surface;
  - paced animation on the callback, focused input immediate;
  - zero wake-ups when idle, no global timer;
  - presentation feedback with output and clock identity.
  - Atomic multi-window presentation is not guaranteed by any backend; batch ready siblings
    opportunistically.
- **macOS:**
  - AppKit on the process main thread (the Go launcher locks the initial goroutine there);
  - a small Objective-C bridge (NSApplication, NSWindow/NSPanel, NSView, menus, pasteboard,
    drag, `NSTextInputClient`);
  - CAMetalLayer sized in backing pixels and rebuilt on display migration;
  - per-layer `CAMetalDisplayLink` (ProMotion);
  - on-demand rendering when idle, paused when occluded.
- **Threading:**
  - a native/UI event owner (main thread on macOS) and a locked render owner per device;
  - snapshots go through a bounded per-window mailbox where only obsolete drawings are
    superseded;
  - input, edits, a11y actions, configure/close and resource destruction stay ordered;
  - native targets are destroyed only after render completion acknowledges them.
  - Rationale: the uidd experiment (RESULTS §25) showed a separate GPU owner keeps input flowing
    through a 500 ms GPU stall.

## 6. Accessibility, theming, hot reload

- **Semantic snapshot** published with layout: stable IDs, roles, labels/values, states,
  relations, actions, order, focus, bounds, text and selection ranges.
  - Bridges answer from the last coherent snapshot.
  - Actions route through the same commands as input.
  - Linux: AT-SPI2 over D-Bus (Accessible, Component, Action, Text/EditableText, Selection,
    Value).
  - macOS: NSAccessibility.
  - Acceptance criterion (not yet met): verified with Orca and VoiceOver.
- **Theme reload is a resource transaction:**
  - parse, validate, compile shaders and resolve fonts off the UI path;
  - publish one generation at a frame boundary;
  - keep the previous one on failure;
  - invalidate exactly what changed (layout for metrics, paint for colours, pipelines for
    shaders).
- **UI code reload:** developer reload restarts the Go process with optional serialized state.
  No Go plugin ABI.

## 7. Toolkit scope (proposed: the middle tier)

| Tier | Contents | Assessment |
|---|---|---|
| Renderer + window host | canvas, text, windows | ship first; every app otherwise rebuilds focus, editing and a11y |
| **Accessible desktop controls** | keyed composition, stack/flex layout, focus/actions, buttons, menus, scroll/virtual lists, single- and multi-line editor, theme resolution | **recommended target**, built against real launcher, notification and chat flows |
| Full framework | rich documents, tables/docking, declarative tooling, broad catalog | only with a named consumer |

## 8. Benchmarks: how "beat Qt / match GPUI" is decided

- **Two comparisons:**
  1. replay an equivalent draw list offscreen (renderer only);
  2. idiomatic visible workloads per toolkit: GPUI, Qt Quick, Qt Widgets, GTK4/GSK, Godot.
- **Rules:** pinned versions, release builds, each toolkit's production setup plus a matched
  backend subset.
- **Traces:**
  - launcher: cold/warm open, one key after idle and next to an animation;
  - terminal: echo, dense scroll, sparse updates, ligatures and emoji, one and six windows;
  - virtualized chat: RTL/CJK/emoji, images, selection, IME and a11y active;
  - bar/notification: custom shader, translucent overlap, blur, rapid resize, mixed outputs.
- **Metrics:**
  - presented-revision latency p50/p95/p99, missed refreshes, CPU per change;
  - GC/cgo profiles, PSS, GPU memory, energy;
  - image correctness.
- **Hardware:** Intel/AMD/NVIDIA on Wayland and Apple silicon, at fixed 60/120 Hz and VRR.
- **Proposed rule:**
  - *matches GPUI* on a workload: the paired 95 % upper bound of added p99 latency is < 1 ms and
    missed refreshes rise by < 1 pp;
  - *beats Qt/GTK/Godot*: ≥ 10 % better p99 input latency or p99 frame time/missed refreshes,
    with no regression on the other (decided; see §12).

## 9. Delivery order (proposed)

1. Keep the copied GLES goldens passing.
2. Add the ordered snapshot and the native input and semantics contracts.
3. Prove one material and one HarfBuzz-shaped editable mixed-script row on all three backends,
   plus a terminal row with ligatures and procedural box glyphs.
4. Switch logis over through an adapter.
5. Ship the second app (the notification server) and publish paired measurements.

## 10. Where the two designs differed

- **Wayland transport.** Claude: logis's pure-Go wire with own dmabuf presentation (better input
  latency while animating, grouped commits). astra: standard Vulkan WSI and EGL WSI, which both
  need libwayland's `wl_display`. A pure-Go wire therefore means own dmabuf presentation on every
  Linux backend. → decision ticket.
- **Batching.** Claude: GPUI-style overlap reordering from the start. astra: adjacent batching
  first, reorder on measured need. Adopted: astra's order.
- **macOS validation.** astra wants a real Mac before APIs stabilize, but Nick has none. →
  decision ticket.

## 11. Contracts to settle before migration (review 17)

- **Executor packet** (decision: one native crossing per ready batch).
  - Go owns draw order, adjacent batching, damage, logical resource lifetimes and pass
    dependencies.
  - Each executor translates the *declared resource use* (reads/writes, formats, load/store) into
    native encoders, synchronization (Vulkan barriers/layouts, Metal encoders/fences) and
    retirement acknowledgments.
  - The packet is backend-neutral, **not Vulkan-shaped**: Metal must not emulate layouts,
    barriers or swapchains.
  - It stays private until one compute-then-draw fixture runs identically on both backends.
  - Resource creation and callbacks are counted separately from the hot submission.
- **Snapshot and lifetime.**
  - Per-window immutable revisions carry: surface generation, size/scale, damage, ordered draws,
    retained resource versions.
  - Only pending draws whose effects can be discarded may be replaced. Persistent compute writes,
    uploads, readbacks and destruction need ordered completion or explicit cancellation.
  - Asynchronous upload data is copied into owned storage.
  - An exported slot retires only after local GPU use *and* compositor release.
- **Device loss.** Handles carry a device epoch. On loss: fail outstanding work, invalidate old
  handles, rebuild from CPU recipes or tell the app to reset GPU-only state.
- **Multi-window.**
  - Each window has its own pacing, pool generation and feedback.
  - Test: delay one window's release during resize/close and check that a focused sibling still
    presents.
  - Grouped commits give no cross-window atomicity guarantee.
- **Text identity.**
  - Pin font, face index, variation axes, features and direction in every shaped run.
  - On macOS, shape with the exact face/tables Core Text selected and draw those glyph IDs at the
    computed positions on that same instance. A silent face substitution would draw different
    characters.
- **Offsets.** Explicit conversion between UTF-8, grapheme clusters, platform character offsets
  and Cocoa UTF-16 ranges, shared by editing, IME and accessibility.
- **Developer restart.** Restores versioned app state (draft, selection, scroll), ends the old IME
  transaction, reacquires native services. A terminal's PTYs need a surviving owner (the session
  server). Never replay actions.
- **Comparison counting.** Presented, superseded and discarded work are all counted against the
  same input trace, so dropping late revisions cannot improve p99. A p99 frame-interval budget is
  defined per refresh rate.

## 12. Review 17: proposed order and open points

**Proposed order (supersedes §9):**
1. **Linux presenter spike** (the riskiest assumption: our own dmabuf presentation decides
   whether any window opens):
   - one surface, a three-buffer pool, revision stamps in opposite corners;
   - one delayed GPU submission, reuse cycles, a resize with an old buffer outstanding;
   - capture the composed output and match stamps to presentation records.
   - **Pass:** import succeeds, stamps match on every checked presentation, no premature reuse,
     progress after resize.
   - Hardware: proprietary NVIDIA, with Intel as control. Plus the wl_shm fallback.
   - The Intel dmabuf experiment saw 240 stale reads in 241 delayed frames with driver-implicit
     fencing, and the uidd prototype never checked displayed pixels.
2. **Metal CI probe:** a named runner image, a real Metal device, known pixels from a
   compute-then-draw readback.
3. One shared material (compute + draw fixture) on both backends.
4. One editable accessible row: mixed-script text, selection, IME, an AT-SPI field.
5. The terminal row.
6. logis panel parity (including the CRT, glitch and custom passes left out of the import), then
   migration. logis stays on its working version until then.

**Presenter spike result (2026-11-29).** Own dmabuf presentation with the implicit-sync bridge
is pixel-correct on Intel (asteria, 60 Hz) and NVIDIA (persephone, RTX 4070 SUPER,
nvidia-open 620.73.04, 120 Hz):
- 0 stale, torn or undecodable captures; resize works; no premature reuse; the checker's
  injected-stale self-test is caught on both GPUs;
- niri waits exactly for our fence (NVIDIA: late frames presented 49.6 ms / 216 ms after commit
  with 40 / 200 ms holds) and does not wait without it, so hololith always installs the fence;
- method lesson: niri serves screencopy only at its next redraw, so the checker needs another
  client keeping the output busy to see the stale window.

Data: `nerdwave-uid/research/results/present-spike-*.jsonl`. Still open: the wl_shm fallback.
AMD and syncobj come later.

**Review-17 decisions (Nick, 2026-11-29):**
- **Presenter spike first:** Intel (asteria) as control, plus an NVIDIA machine Nick names
  (ticket "Spike: pixel-verified own dmabuf presentation").
- **Shaper:** a timeboxed coverage gate. On a slip, narrow the advertised coverage and keep the Go
  shaper.
- **Accessibility:** designed in from the start. A small spike gets one editable field working
  through AT-SPI with Orca to validate the API; after that the bridges stay unimplemented while
  the semantics stay in the API.
- **"Beats" Qt/GTK/Godot on a workload:** ≥ 10 % better p99 input latency *or* p99 frame time /
  missed refreshes, with no regression on the other. CPU, memory and idle cost are reported only.
- **Metal probe:** keep paid runs minimal.
  - Manual dispatch only, with a short timeout.
  - Try the free standard runner first; use the paid GPU runner only if the free one has no
    usable Metal device.
  - Later Metal checks are rare, batched, manual runs.
