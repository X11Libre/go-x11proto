# XLibre HDR protocol and XTS testbed — design checkpoint

**Status: design draft only. No wire ABI or extension API is approved by this document.**

This document describes the Go testbed's role and records the currently approved
color-pipeline decisions plus the remaining owner decision gates. The normative
technical working document is
`metux/wormhole-0:master/X11LIBRE_HDR_COLOR_MANAGEMENT_SPEC.md`; that specification
and explicit owner decisions take precedence over this summary.

## 1. Scope and repository boundaries

- `X11Libre/go-x11proto` is the protocol experiment and client/test-program
  repository. Prototype code and tests are Go.
- XCB/xcbproto and generated libxcb bindings are deferred.
- The Xserver implementation target is `X11Libre/xserver:master`.
- Do not revive the stale `wip/hdr-prep` or import the historical
  `cepelinas9000/xserver:wip/x11hdrV2` as a bulk patch.
- Keep Xserver-core changes limited to work demonstrably required for HDR.
- FD transfer must follow the established DRI3/Xtrans connection-FIFO
  semantics. Do not invent HDR-specific framing, ordering guarantees or
  transport hardening.

The Go testbed's request-side FD support is merged in PR #7. The receive-side
FIFO implementation is in PR #11; its exact-head push and pull-request CI runs
were reported green at the 2026-11-30 checkpoint. It remains a separate
transport change and must not be conflated with HDR protocol semantics.

## 2. Current approved color-pipeline decisions

These are owner-approved design decisions, not guesses made by this testbed
document:

- The X server performs per-window source color transformation.
- When a compositor is active and explicitly negotiates the color-managed
  handoff, it receives already transformed window buffers. The compositor
  performs spatial composition (stacking, placement, clipping, alpha, effects
  and blending); it does not perform the per-window source conversion.
- The negotiated compositor-facing working space is linear BT.2020, D65,
  output-independent, with neutral RGB 1.0 representing 203 cd/m².
- The negotiated handoff uses RGBA IEEE-754 binary16 (FP16), linear and
  premultiplied alpha. Capability negotiation and a valid fallback are
  mandatory.
- Unmanaged legacy windows use an implicit sRGB/D65 source profile. In the HDR
  color-managed path, session-wide `LegacySDRReferenceWhite` defaults to
  203 cd/m²; 80 or 100 cd/m² are configurable alternatives. This setting is
  not per-output. An explicit Color Description overrides the legacy profile.
- Relative-colorimetric RGB sources with a white point different from D65 use
  fixed ICC linear Bradford chromatic adaptation, full adaptation only.
  Relative-colorimetric RGB and absolute-colorimetric XYZ/already-adapted PCS
  semantics must be explicitly distinguished to prevent double adaptation.
- Dynamic metadata, if required, is associated atomically with the relevant
  buffer/Present frame, not raced through a mutable per-window property.
- Sink EDID capability, source Color Description, output mode configuration
  and final composed-frame HDR metadata are distinct data.

The exact wire ABI, extension name, opcodes, enum values, numeric encodings and
some transfer-function policies remain open. This document does not freeze
them.

## 3. Architectural separation

### Source description

A versioned immutable Color Description represents source semantics: primaries,
white point, transfer function, reference white and luminance semantics.
Current design direction is to associate static source semantics with a Window.
Dynamic/per-frame metadata belongs to the corresponding buffer/Present
transaction.

A description is not a buffer format. Storage format independently describes
component layout, precision, planes, strides/modifiers, alpha representation
and synchronization.

### Server transformation and compositor handoff

The server transforms each window into the negotiated common working space
before the compositor receives it. Legacy Composite behavior remains unchanged
unless the compositor explicitly negotiates the color-managed handoff.

The legacy `CompositeNameWindowPixmap` resource names a reference to the
current off-screen pixmap; it is not automatically retargeted when the window's
pixmap changes. Present can replace the window pixmap, and resize/map lifecycle
creates new storage generations. A one-time transform at name time is therefore
insufficient.

The design investigation favors a versioned color-managed Composite handoff
that describes the transformed buffer, format/modifier, dimensions/planes,
working space, synchronization and generation/lifetime. Transport may use
pixmaps, DRI3 FDs or another handle; it is not selected yet. Old generations
must remain valid while clients retain references.

### Output configuration and KMS

Per-output sink capabilities and selected output state are separate from
source descriptions. EDID advertises what the sink supports; it does not
describe the frame being sent.

Colorspace and max-bpc configuration are persistent per-output state. The DRM
`HDR_OUTPUT_METADATA` blob describes the final composed frame. It must not be
copied from EDID or inferred from a source window's metadata.

For modesetting, these properties need to be committed atomically with the
physical framebuffer presentation. Present may queue flips, fan out across
multiple CRTCs, and use TearFree fake/physical flips; metadata therefore needs
to be captured for the exact physical frame, not read from a mutable
"latest metadata" slot.

Owner-approved direction: color-specific output configuration uses typed,
versioned Color Management requests; RandR remains the mode/geometry and
read-only capability/effective-state surface. When the color-managed
compositor handoff is negotiated, the compositor supplies final composed-frame
metadata and the Xserver binds it atomically to the physical presentation.
Dynamic metadata is deferred from v1. The mixed SDR/HDR aggregation policy
remains open.

## 4. Go XTS test-program requirements

The live protocol tests belong in `go-x11proto/xts/` and must exercise the raw
wire protocol. They should not merely test a client-side wrapper or mock the
server.

### Optional execution gate

The normal `go test ./xts/...` run must compile the HDR test code but skip
actual HDR execution unless `XTS_HDR=1` is set.

- Without `XTS_HDR=1`: report a clear Go test **SKIP**. This is the default
  for ordinary CI jobs that use Xvfb or Xephyr.
- With `XTS_HDR=1`: absence of the required HDR extension, unsupported
  protocol version, or missing negotiated HDR capability is a **FAIL**, not a
  skip. An explicitly requested HDR run must not silently pass without
  exercising the feature.
- A dedicated/manual CI job may later set `XTS_HDR=1` and point
  `XTS_XSERVER` at a genuinely HDR-capable server build.
- Xvfb/Xephyr are not HDR-capable merely because the harness can launch them.
  They remain useful to compile the test and verify the default skip path.

The existing `xts/main_test.go` harness already launches a private server and
runs the suite in both client byte orders. The HDR test should use the existing
harness and environment contract; it must not start a second server or touch
the user's desktop session.

### Test coverage after the wire contract is approved

1. Extension discovery and version negotiation.
2. Capability negotiation, including clean fallback when the server or
   compositor does not support the color-managed handoff.
3. Color Description creation, query, binding to a Window, replacement and
   clearing; invalid values and resource lifetime/error behavior.
4. Explicit distinction between an unmanaged legacy sRGB window and an
   explicitly described source.
5. Negotiated Composite handoff: working-space identity, FP16 format,
   premultiplied alpha, dimensions, synchronization and generation/lifetime.
6. Present/frame-associated static final-frame metadata ordering and exact
   one-shot pairing, once the companion request ABI is approved. Dynamic
   metadata is deferred from v1.
7. Output capability/configuration discovery and failure/rollback semantics
   once the owner selects the API.
8. Both little- and big-endian clients through the existing harness.
9. FD-bearing operations must follow the existing DRI3 FD contract. Tests
   verify the HDR operation's use of that contract, not stronger transport
   guarantees.

Do not write a test that assumes an extension name, opcode, request layout or
property name before those are approved. Do not mark an unimplemented stub as
an HDR test.

## 5. Remaining owner decision gates

The following are not resolved by this document and must not be selected
implicitly during implementation:

1. Exact client extension/API and versioning, including capability discovery.
2. Color Description wire fields, enum values, fixed-point formats, units,
   validation ranges and error behavior.
3. Whether v1 metadata binds only to a Window or also exposes an explicit
   Pixmap/buffer description API; inheritance and lifetime semantics.
4. The versioned Composite handoff contract, transport handle, synchronization,
   resize/Present generation and old-buffer lifetime.
5. Exact PQ/HLG semantics, reference/peak luminance interpretation and
   non-finite/out-of-range FP16 policy.
6. Exact fields, enum values, units, privilege model and wire ABI for the
   already owner-approved typed, versioned output-configuration API; supported
   Colorspace/max-bpc discovery and fallback.
7. Mixed SDR/HDR aggregation and tone-mapping policy for the final composed frame.
8. Exact companion request ABI, compositor authorization model, frame token
   and Present/physical-flip association mechanism for final-frame metadata.

## 6. Current implementation checkpoint

- Xserver PR #4240 is the bounded, read-only EDID/CTA/HDR capability parsing
  prerequisite. It is not output signaling, client protocol or rendering.
- Go-x11proto PR #7 provides request-side SCM_RIGHTS support.
- Go-x11proto PR #11 provides the receive-side connection FIFO and is a
  separate Draft PR pending owner review.
- This document is a design/test-plan artifact only. It adds no protocol
  implementation and makes no claim that an HDR-capable server currently
  exists.

## 7. Output configuration API direction (owner-approved direction, 2026-11-30)

The output-configuration API should be part of the same versioned Color Management extension, using typed requests and replies. Do not implement HDR output configuration by writing generic RandR output properties or by exposing raw DRM property IDs to clients.

RandR remains useful for output identity, geometry, modes, and read-only presentation of discovered capabilities/effective state. The versioned Color Management API is the authoritative control surface for the color-specific output configuration.

Conceptual operations (names are descriptive only; no wire names/opcodes/layouts are assigned):

- `QueryOutputCapabilities`: discover the color spaces, EOTFs, component depths and other output modes the complete active backend can actually use, constrained by sink capabilities.
- `GetOutputConfiguration`: retrieve the currently requested and successfully committed color configuration, with enough state/generation information to distinguish it from a pending request.
- `SetOutputConfiguration`: submit a typed per-output configuration transaction. The server validates the requested combination against the current mode, sink, DDX and KMS capabilities, then commits the relevant backend state atomically. The new state becomes visible only after a successful commit; validation or commit failure leaves the prior working configuration intact.

Mode timing remains under the existing RandR mode model. This API direction concerns color-specific output state such as output colorspace, EOTF and component depth; exact fields, enum values, units, privilege model, request/reply ABI and transaction-generation semantics remain to be designed.

The API must distinguish:
- sink capabilities discovered from EDID;
- the persistent selected output configuration;
- final composed-frame HDR metadata associated with a particular physical presentation.

The last item is **not** part of the persistent output configuration. The owner-approved authority is the compositor that has negotiated the color-managed handoff; the Xserver validates and binds its metadata atomically to the physical presentation. Dynamic metadata is deferred from v1. The mixed SDR/HDR aggregation policy remains open. A preferred one-shot companion request for Present association is proposed in §9, but its exact ABI and internal Present-to-DDX plumbing remain open. Do not add a mutable per-output "current frame metadata" setter or infer final-frame metadata by copying EDID or a source window's metadata.

This is an approved API direction, not wire-ABI approval or implementation authorization. The durable owner-decision record is `metux/wormhole-0:master/decisions/2026-11-30--hdr-versioned-output-configuration-api.md`. The XTS test plan should eventually cover capability discovery, valid/invalid configuration requests, unsupported combinations, atomic failure/rollback and state readback. Those live protocol tests remain gated by `XTS_HDR=1` until a real HDR-capable Xserver is available.


## 8. Final composed-frame metadata authority (owner-approved direction, 2026-12-01)

When a compositor explicitly negotiates the color-managed handoff, it supplies
metadata describing the final composed frame. The Xserver validates the
metadata and remains responsible for applying it to KMS, associating it
atomically with the exact physical framebuffer presentation/flip.

Without a negotiated color-managed compositor, the Xserver supplies final-frame
metadata only when its own output path owns and can determine the final frame
semantics. It must not infer frame metadata from EDID sink capabilities or an
arbitrary source window. If it cannot establish valid metadata, it uses a safe
non-HDR signaling/fallback path.

Dynamic metadata is deferred from v1. The mixed SDR/HDR aggregation and
tone-mapping policy remains open; compositor authority does not decide how
multiple source windows are combined.

Metadata must be immutable state captured for the frame it describes, not a
mutable per-output “latest metadata” slot. It must follow queued flips,
multi-CRTC fan-out, clone outputs and TearFree fake-to-physical flip deferral.
The KMS metadata blob must be committed atomically with the framebuffer/plane
state for that physical presentation. Failed validation or atomic commit must
not publish the new metadata as effective state.

Still open: exact companion request, compositor authorization/ownership
rules, frame token and Present association mechanism, and wire ABI. This
decision is not implementation authorization.

Durable decision record:
metux/wormhole-0:master/decisions/2026-12-01--hdr-final-frame-metadata-authority.md.


## 9. Proposed v1 Present companion request for final-frame metadata

**Preferred design proposal for owner review. This is not a wire-ABI decision
or implementation authorization.**

Use a separate Color Management extension request to associate the
compositor-supplied final composed-frame metadata with an existing
`PresentPixmap` request, leaving the Present wire protocol unchanged.

Conceptual operation name: `AttachPresentFrameMetadata` (descriptive only;
no extension name, opcode, request layout, field encoding or error number is
assigned).

The request identifies a target Window, the exact `CARD32` Present serial,
and a bounded typed v1 static final-frame metadata value. The server derives
the sending Client. Only the client authorized as the negotiated
color-managed compositor may use the request; the exact authorization model
remains open. The metadata describes the complete final composed frame after
composition and compositor-owned tone/gamut mapping, not a source window or
only the changed damage region.

### One-shot pairing

- The request arms exactly one pending record per client.
- The next `PresentPixmap` from that client must match both Window and serial.
  On match, the server consumes the record exactly once. On mismatch, the
  Present request fails and the pending record is discarded; it must never
  silently attach to a later request.
- A second companion request while one is armed is rejected. This bounds
  pending memory and avoids an unbounded orphaned metadata queue.
- Clear the record on client disconnect and target Window destruction. If
  matching Present validation or scheduling fails, release the consumed
  metadata rather than leaving it armed.
- Present serial wrap/reuse is safe because the serial is used only for this
  one-shot wire pairing. Once consumed, the immutable metadata belongs to the
  server's unique internal Present event/frame object.

This allows multiple frames to be pipelined as ordered companion/Present pairs,
but not by arming multiple future frames at once.

### Present-core and DDX path

The natural ownership point is the existing internal `present_vblank` object,
which already owns the Window, Pixmap, Present serial, fences and scheduling
state. It should hold an immutable metadata reference through queueing,
completion, abort or destruction.

Present's internal 64-bit `event_id` is passed to the modesetting Present
hook for both direct flips and TearFree fake flips. Use that server-generated
event ID to retrieve/copy the metadata into the DDX-owned flip event; do not
use the client 32-bit serial as a driver/KMS lifetime key.

Avoid casually extending the driver-facing `present_screen_info` structure:
it lives in `include/present.h`, and current `present_screen_init()` copies
the complete structure. A versioned callback extension would require
version-aware size/copy handling so old out-of-tree drivers are never
over-read. An additive accessor keyed by the internal event ID is a candidate
that avoids changing the structure layout; its visibility and ownership
contract need review.

### Physical presentation constraints

- **Direct flip:** carry metadata through the Present event and shared
  multi-CRTC flip data. Each CRTC's atomic request commits the metadata blob
  with that CRTC's framebuffer/plane state. Clone connectors on a CRTC receive
  the metadata for that shared frame.
- **TearFree:** the fake Present flip carries metadata into the existing
  per-CRTC TearFree FIFO with the same `tearfree_seq` generation as the
  displayed contents. The later physical flip selects metadata from the
  eligible queue generation. Existing TearFree notification logic can retire
  multiple fake Present events on one physical flip; if updates coalesce, the
  latest eligible metadata is the candidate, provided every metadata-bearing
  Present describes the complete resulting frame after its update.
- **Ordinary copy path:** the existing copy path has no exact physical flip
  transaction. A metadata-bearing Present must not silently use it. Reject
  copy-only requests before scheduling, or report a skipped presentation if
  a later flip attempt falls back to copy. Apply the same fail-closed rule if
  a TearFree fake/physical flip cannot carry and commit the metadata.
- **Failure:** failed validation or KMS commit must not publish the new
  metadata as effective state, and must not retry the frame as an untagged
  copy while leaving HDR signaling enabled. Unflip, DPMS, disable, modeset
  and hotplug must preserve or clear metadata consistently with the actual
  scanned-out framebuffer.

The current modesetting path fans one shared framebuffer flip out into
separate per-CRTC commits. Partial success across CRTCs is possible; the
required rollback/disable policy remains open. Whether extended-desktop
outputs may need distinct metadata values also remains open; this proposal
initially assumes one metadata value for the shared submitted desktop frame.

### v1 scope and tests

The companion request carries static final-frame metadata only. Dynamic
metadata remains deferred from v1. Exact typed fields, units, authorization,
output selection, companion request ABI, per-CRTC partial-failure policy and
the Present-core-to-DDX accessor remain open.

Required raw Go XTS coverage after ABI approval: correct/mismatched Window and
serial, missing companion, duplicate arm, one-shot consumption, serial
wrap/reuse, client disconnect, Window destruction/XID reuse, and both byte
orders. Present-core tests must cover metadata lifetime through wait fences,
queued/ready flips, completion, abort and scheduling failure. Modesetting
tests must cover direct flip, multi-CRTC, clones, TearFree generation
deferral/coalescing, copy-only rejection, flip failure, unflip, DPMS, hotplug
and DRM blob lifetime.

Live HDR XTS remains gated by `XTS_HDR=1` and requires a genuinely
HDR-capable Xserver. Do not invent a wire test before the request ABI is
approved.


## 10. Current-source audit constraints (2026-12-01)

The normative source audit is recorded in
`metux/wormhole-0:master/X11LIBRE_HDR_COLOR_MANAGEMENT_SPEC.md` §§30.47–30.49.
The following details refine §9 and must be preserved by later protocol and
implementation work.

### Present metadata accessor

The internal Present event ID is assigned before scheduling. A direct-flip
callback runs while its `present_vblank` is on `present_flip_queue`, but the
TearFree fake-flip callback runs after the vblank has been unlinked and before
it is reinserted on `present_exec_queue`. An accessor that only searches the
global queues will therefore fail for TearFree.

A candidate is a private, synchronous callback-context pointer in
`present_screen_priv`, scoped around both DDX `present_flip()` calls. An
additive accessor validates the 64-bit event ID and copies the immutable,
bounded metadata into DDX-owned storage. It must not return a borrowed pointer
whose lifetime ends when the callback returns. Do not extend the
driver-facing `present_screen_info` structure without a separately reviewed,
version-aware ABI design.

### TearFree eligibility is not sufficient for safe metadata commit

The existing FIFO snapshots `trf->flip_seq` into each fake Present event:
zero means eligible for the next physical flip; nonzero means defer. On
successful physical completion, zero entries are retired in FIFO order and
nonzero entries are reset to zero for the following generation. Multiple
eligible Presents can therefore coalesce into one physical frame; the last
eligible metadata is the candidate only when it describes the complete
post-update frame.

However, current abort/failure paths are not metadata-safe. TearFree abort-all
uses the normal completion callback because pixel updates have already been
blitted. If the physical flip cannot be queued or is aborted, the fallback
copies damage into the current front buffer without a framebuffer flip, yet
the fake Present events still complete normally. A Present completion on this
path does not prove that metadata was committed with a physical frame.
Metadata-bearing TearFree Presents must remain blocked until a safe failure
and non-HDR transition policy is designed. The current fake-event FIFO is
also tracked on the reference CRTC, while physical TearFree flips run
independently per CRTC; per-CRTC metadata association remains open.

### KMS and multi-CRTC constraints

- The current non-atomic modesetting path uses `drmModePageFlip()`; it cannot
  atomically commit connector HDR metadata. Metadata-bearing direct flips
  require atomic KMS or an explicitly designed safe fallback.
- Direct flips are submitted as independent commits for active CRTCs. If a
  later CRTC fails after an earlier commit was queued, the earlier commit is
  not rolled back by the current error path. v1 must define a policy for
  partial multi-CRTC success before implementation.
- No metadata-bearing request may silently fall back to an untagged copy while
  HDR signaling remains effective.

These are design blockers and test requirements, not wire-ABI approval or
implementation authorization.


### Conservative v1 eligibility candidate

The normative spec §30.48 records a possible fail-closed v1 boundary, still
awaiting owner decision: metadata-bearing Present requests proceed only when
the Present core selected a direct flip. If direct flip is unavailable, the
request is completed as Skip before copying pixels or entering TearFree's fake
flip path. If the DDX/KMS direct-flip callback rejects the request, it must
complete as Skip rather than falling back to an untagged copy. The modesetting
path must also require atomic KMS. This reuses the existing Present
`present_vblank_scrap()` / `present_execute_post()` skip and idle lifecycle.

This would defer TearFree metadata presentation in v1 while leaving ordinary
TearFree behavior unchanged. Whether multi-CRTC partial success is accepted
per CRTC or metadata-bearing Present is initially restricted to one CRTC
remains an owner decision. This is a conservative candidate, not an approved
implementation boundary.
