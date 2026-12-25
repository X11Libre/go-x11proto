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


## 9. Owner-approved v1 Present companion-request direction

**API direction approved; exact wire ABI, authorization and implementation remain
open.** The normative source is
`metux/wormhole-0:master/X11LIBRE_HDR_COLOR_MANAGEMENT_SPEC.md` §§30.45–30.55.

Use a separate Color Management extension request to associate final
composed-frame metadata with a following `PresentPixmap`; do not change the
Present wire protocol. The descriptive operation name is
`AttachPresentFrameMetadata`. It identifies a Window and the exact CARD32
Present serial, carries a bounded typed v1 static metadata value, and derives
the sending Client from the X11 connection. The negotiated color-managed
compositor is the metadata authority. The exact compositor authorization
mechanism remains an owner decision.

### One-shot pairing and lifetime

- Permit one armed companion record per client.
- The next Present request must match both Window and serial. On match, consume
  the record exactly once. On mismatch, fail the Present and discard the
  pending record; never attach it to a later request.
- Reject a second companion request while one is armed. Clear pending state on
  client disconnect and target Window destruction/XID reuse.
- If the matching Present fails validation or cannot be scheduled, release the
  consumed metadata instead of retaining it for a later request.
- After pairing, the immutable metadata belongs to the server's unique
  internal Present frame/event identity. The client CARD32 serial is only the
  wire pairing key; the server's 64-bit Present event ID is the internal
  lifetime key.
- Do not use a mutable per-output "latest metadata" slot. The metadata
  describes the complete final composed frame after compositor spatial
  composition and compositor-owned tone/gamut mapping, not a source window or
  only the changed damage region.

A separate cancellation request is only a candidate. It is not part of the
owner-approved direction and must not be added to the v1 request set without
an explicit decision. Attach failure versus a Present already queued behind
it also needs a precise protocol rule; the Present must never become silently
untagged.

### Owner-approved physical-presentation eligibility

The owner selected the single-active-CRTC policy in spec §30.50:

- Exactly one active CRTC is required. Recheck immediately before the first
  KMS submission. Reject/skip before any submission if more than one CRTC is
  active. Extended desktop is unsupported for metadata-bearing Present in v1.
- Multiple cloned connectors sharing that one CRTC may be eligible only when
  one atomic commit applies the common framebuffer and matching metadata to
  every attached connector.
- Metadata-bearing Present must use the existing eligible direct-flip path.
  Copy-only and TearFree fake-flip paths are skipped before any pixel copy or
  fake-flip registration. Ordinary non-metadata copy/TearFree remains
  unchanged.
- Atomic KMS is mandatory. Reject metadata-bearing Present on the legacy
  non-atomic `drmModePageFlip()` path.
- If validation, direct-flip eligibility, DDX submission or the single-CRTC
  atomic commit fails synchronously, use Present's existing Skip/Idle
  lifecycle. Never fall through to an untagged copy and never make rejected
  metadata effective.

These are approved v1 constraints, not wire-ABI assignments. They supersede
the earlier multi-CRTC and TearFree candidates in this document.

### Present and DDX implementation boundary

The Present vblank is the natural owner for the immutable metadata after
one-shot pairing. Use the server event ID for internal lookup and DDX handoff.
Do not append fields to the driver-facing `present_screen_info` structure;
old out-of-tree drivers must not be over-read. A private copy-out accessor is
the candidate, with bounded value semantics and explicit ownership.

The v1 path excludes TearFree fake flips, so it must not rely on the fake-flip
callback's temporarily unlinked vblank. Direct-flip lookup must still validate
the event ID and copy metadata into DDX-owned storage before the Present
vblank can be destroyed.

### Accepted KMS submission and physical lifetime blocker

The pageflip queue audit in spec §§30.52–30.55 found that the current
modesetting queue can cancel userspace event bookkeeping after a nonblocking
KMS commit has already been accepted. That cancellation is not proof that the
physical flip did not happen.

Keep three lifetimes distinct:

1. Logical Present/client completion.
2. Accepted KMS submission/event record.
3. Current scanout framebuffer and metadata state.

A successful DRM event confirms that the new frame became current; it does not
make that new frame immediately reusable. The previous current-scanout frame
can be retired on confirmed replacement. An accepted submission must survive
logical cancellation and Screen-generation rollover until its physical outcome
is reconciled. The entity/device-lifetime ownership model in §30.55 is still a
candidate, not an approved implementation.

Do not release Present pixmap ownership, metadata state or physical references
from an asynchronous DDX queue-abort callback. Do not enable metadata-bearing
Present until accepted-commit retirement, current-scanout replacement and
screen/device teardown have a safe, tested lifecycle.

### Static metadata value

V1 is limited to CTA-861 static metadata Type 1; dynamic metadata is deferred.
The current candidate is a fixed field sequence independent of Linux DRM
structures:

- extension-defined EOTF and metadata-descriptor enums;
- three CIE 1931 RGB primary xy pairs and one white-point xy pair, CARD16 in
  units of 1/50000;
- maximum mastering luminance, CARD16 cd/m²;
- minimum mastering luminance, CARD16 in 0.0001 cd/m²;
- MaxCLL and MaxFALL, CARD16 cd/m².

Do not copy a Linux UAPI structure as the wire ABI. Numeric enum assignments,
zero/unknown semantics, cross-field luminance checks and exact request size
remain open. The recommended EOTF/output-configuration match must be reviewed
before schema freeze.

## 10. Client protocol and Go XTS implementation gates

The initial client/testbed implementation is Go-only in
`X11Libre/go-x11proto`. XCB/xcbproto and generated libxcb bindings are
deferred. The Go library needs the established DRI3 connection-level
SCM_RIGHTS FIFO in both directions:

- request-side FD sending for FENCED ReleaseBuffer;
- reply-side FD receiving for AcquireBuffer;
- declared FD order/count and explicit caller ownership/close rules;
- no byte-marker offsets, request-bounded reads, special barriers or
  HDR-specific transport API.

The receive FIFO is implemented in go-x11proto PR #11 at
`888d1eca72ca39831234fcdbd2da2aab68bc3ab9`; its exact-head CI passed all
three jobs. The PR remains Draft and awaits review/merge. It is independent
transport groundwork, not an IRIS wire-protocol implementation. Review it
against the owner-selected DRI3 FIFO model and keep it separate from protocol
semantics.

### Raw Go XTS requirements after wire-ABI approval

- both client byte orders and exact request/reply lengths;
- extension discovery/version negotiation and unknown feature handling;
- output capability discovery and configuration transaction/rollback/readback;
- one-shot Window/Present-serial match, mismatch, duplicate arm, missing
  companion, client disconnect and Window destruction/XID reuse;
- compositor authorization and per-Window Composite ownership checks;
- single active CRTC acceptance; multi-CRTC rejection before submission;
- clone connectors on one CRTC; copy/TearFree skip; non-atomic KMS rejection;
- metadata validation, EOTF/configuration consistency and stale configuration
  generation behavior;
- AcquireBuffer descriptor ordering, NOT_READY/no-FD and READY/object-plus-
  producer-fence cases; FENCED/NO_USE ReleaseBuffer and Lease lifetime;
- Present/KMS accepted-submission retirement and no premature pixmap reuse.

Ordinary CI compiles and runs non-HDR tests. HDR protocol execution remains
gated by `XTS_HDR=1`; when explicitly enabled, missing IRIS capability is a
failure, not a skip. Do not invent a wire test before the request ABI is
approved.

## 11. Remaining owner decisions

The next protocol-design review must resolve, without silently assigning
opcodes or field values:

1. Extension version negotiation and compatibility behavior.
2. Capability feature identifiers, record encoding and per-screen versus
   per-connection scope.
3. Exact output-configuration fields, transaction completion/status model,
   generation semantics and authorization.
4. Static metadata enum assignments, zero/unknown semantics and
   cross-field validation.
5. Compositor-role authorization and the per-Window Composite manual-owner
   check.
6. Attach validation failure when Present is already queued; whether a
   cancellation operation is needed.
7. Exact Context epoch, Surface token, Generation and Lease wire encodings,
   event masks, coalescing and ordering.
8. Xinerama/PanoramiX unsupported reporting and root-to-ScreenRec mapping.
9. Exact FD-bearing request/reply field layouts and descriptor counts.
10. Core versus extension error mapping, validation order, quotas and event
    backpressure.
11. Which Image Description and Pixel Format features are mandatory in the
    first stable IRIS version versus later optional feature groups.
12. Mixed SDR/HDR aggregation and tone-mapping policy for the final frame.

After owner review, the next deliverable is a machine-readable Go protocol
definition, Go bindings and raw XTS tests in both byte orders. Only then should
server request handlers be implemented against the approved schema.
