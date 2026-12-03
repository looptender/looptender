# Cursor admission primitive (source prerequisite)

`internal/lock/admission` is an unused helper prerequisite. Cursor, the adapter
factory, supervision and production migration do not call it. It does not fix
concurrent observation/send delivery by itself, close K1, or add capabilities.

The helper uses exactly one private file, `cursor-admission.lock`, containing
one static byte (`1`). Participants must cooperate on a stable local namespace:
never replace or unlink that object. There is no per-send record, lease
generation, pruning, metadata deletion, repair by replacement or background
worker. Its configured parent may be created by Acquire; Query and
TryHoldExisting create nothing. Existing permissions are not changed.

Acquire checks cancellation before IO, attempts sender exclusion without
waiting, and initializes an empty object only under exclusive ownership. A
preexisting incomplete object can be initialized by its next exclusive owner;
nonempty corrupt objects are refused unchanged. Queries return Unknown for
empty/corrupt objects, detected substitution, unsafe leaf types, unsupported
operations and IO uncertainty. They never lock the object. Verified absence
means no current pending sender, not permission to omit the second query below.
Pending establishes actual exclusion, not validation of unreadable held bytes;
content is checked once the native query reports free.
One-byte initialization is not an atomic snapshot rename or a durability claim;
an interrupted empty object stays Unknown until exclusive initialization.

A future integration would take admission before the existing exclusive
operation lock, retain both through remember and final version publication, and
have Observe query admission both before operation acquisition and freshly
under operation ownership. Nonmutating queries cannot briefly own sender
exclusion or falsely refuse an arriving Send. New observations would then yield
to a pending sender while a previously admitted finite observation drains.
The helper itself supplies no operation wait, reader scheduling, provider
retry, automatic recovery, cancellation of a future launch or Stop behavior.
Existing late-cancellation/version-query rules belong to future Cursor review.

## Platform and migration contract

Darwin uses flock/F_GETLK; Linux uses open-file-description byte-range
F_OFD_SETLK/F_OFD_GETLK; Windows uses LockFileEx and an independent ReadAt of the
locked sentinel byte. Only the exact Windows lock-violation error means Pending;
a successful exact sentinel read means Free. Other errors are Unknown. Each
query uses an independent open description/handle, never a duplicate owner
handle. Unsupported operations refuse without a fallback. Handle creation uses
close-on-exec/noninheritable handles. Windows reads share read/write/delete and
reject a detected reparse leaf. Unix leaf opens use NOFOLLOW/NONBLOCK.

Windows leaf identity is captured eagerly from an attribute-only, no-follow,
fully shared handle before opening the admission object. A deferred path-based
`os.Lstat` identity is insufficient: a later `SameFile` can otherwise resolve a
replacement name. Metadata open/stat/reparse/close failures remain Unknown.
This is detected-replacement protection within the cooperative namespace, not
universal hostile-namespace containment.

Generic lock backends and diagnostic Inspect remain unchanged. In particular,
Linux's diagnostic /proc lock reader cannot prove a negative; it is not this
helper's authority. TryHoldExisting provides a matching noncreating,
noninitializing migration probe. Linux flock does not fence the helper's OFD
lock: adding the filename to generic migration discovery alone is insufficient.
Production migration wiring, root enumeration and existing migration coverage
limits require a separate reviewed integration. No installation or rollout is
implied.

The cooperative contract requires all upgraded callers to use the same stable
object. Regular-file/opened-name identity checks reject detected changes; they
do not defeat arbitrary hostile ancestor swaps, ABA, hardlink sabotage or remote
filesystem semantics. Existing runtime path permissions are not a universal
filesystem security boundary. Old binaries and direct writers remain outside
future integration guarantees.

## Cancellation, cleanup and caller outcomes

Acquire and Query check context and absolute deadlines before work and after
successful or delayed IO, including immediately available locks. Ordinary
filesystem calls themselves can stall: this is no universal wall-clock bound.
No worker goroutine is left waiting on an OS lock. There are no acquisition
retries, polling waits, alternate backends or provider operations.

Release attempts one unlock and one close, synchronously, and caches the exact
result for idempotent/concurrent calls. OwnershipReleased is true if either
unlock or close succeeded; HandleClosed reports only successful close. Either
reported error still produces ErrCleanup. If both fail, ownership is uncertain;
only a fresh kernel query/acquisition on the same object can establish its
availability. It never retries an ambiguous descriptor, steals by age/PID or
replaces a backing file. This does not promise kernel resource reclamation when
both native cleanup calls fail; the failure is explicit. Fault fixtures that
report close uncertainty close their actual fixture handle, or retain sole
fixture cleanup knowledge explicitly, rather than leaking real descriptors.

These helper errors are not adapter delivery results. A future post-Start
cleanup failure must be an ordinary fixed private error explaining that a turn
started and release could not be verified, never ErrNotStarted. The current
supervisor retains the spent attempt, counts/records the failed check and
reports ordinary errors without an immediate Send retry. Success-only context
and goal-copy bookkeeping remains conservative. No caller changes are included.

## Qualification boundary

Native Darwin tests cover same-/separate-process ownership/query isolation,
reader handles, owner death with a surviving child, interrupted initialization,
corrupt/unsafe/substituted leaves, actual file bytes, cancellation/deadlines,
acquire/query/init/unlock/close faults and cached concurrent release outcomes.
The tests exercise the helper, not complete Cursor progress or its conformance
oracle. Linux/Windows compilation is not native qualification. The Linux-only
fixture asserts the generic-flock mismatch when run natively; compilation does
not execute that assertion. Native Linux/Windows execution, filesystem fault behavior, live providers,
installed services and rollout remain separate acceptance work. A synthetic
reported cleanup failure is not native kernel failure evidence.

Native CI selection is registered explicitly: macOS includes the exact helper
package in its whole-package race registry; Windows runs the full package,
including portable process/sentinel/error fixtures. Selection regressions reject
omission and Windows name filtering. Linux retains automatic go-list partition
selection. Registration and local inventory checks are not hosted execution or
native Linux/Windows qualification evidence.
