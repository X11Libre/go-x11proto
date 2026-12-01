# XLibre HDR protocol and XTS testbed — design checkpoint

**Status: design draft only. No wire ABI or extension API is approved by this document.**

This document describes the Go testbed's role and records the currently approved
color-pipeline decisions plus the remaining owner decision gates. The normative
technical working document is
`metux/wormhole-0:X11LIBRE_HDR_COLOR_MANAGEMENT_SPEC.md`; that specification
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

The user-facing output configuration API (RandR properties versus a
versioned color-management request) and the authority/source for final
composed-frame metadata remain open owner decisions.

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
6. Present/frame-associated dynamic metadata ordering, if included in v1.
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
6. Output configuration API: RandR properties or versioned color-management
   requests; supported Colorspace/max-bpc discovery and fallback.
7. Mixed SDR/HDR aggregation and tone-mapping policy for the final composed frame.
8. Exact public request/API, compositor authorization model, frame token and
   Present/physical-flip association mechanism for final-frame metadata.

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

The last item is **not** part of the persistent output configuration. Its authority, aggregation policy for mixed SDR/HDR content, and association with Present/physical flips remain open decisions. Do not add a mutable per-output "current frame metadata" setter or infer final-frame metadata by copying EDID or a source window's metadata.

This is an approved API direction, not wire-ABI approval or implementation authorization. The durable owner-decision record is `metux/wormhole-0` PR #4 (`decisions/2026-11-30--hdr-versioned-output-configuration-api.md`). The XTS test plan should eventually cover capability discovery, valid/invalid configuration requests, unsupported combinations, atomic failure/rollback and state readback. Those live protocol tests remain gated by `XTS_HDR=1` until a real HDR-capable Xserver is available.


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

Still open: exact public API operation, compositor authorization/ownership
rules, frame token and Present association mechanism, and wire ABI. This
decision is not implementation authorization.

Durable decision record:
metux/wormhole-0:decisions/2026-12-01--hdr-final-frame-metadata-authority.md.
