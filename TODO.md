# tbc-on-netdevsim — work in progress

Status and findings for enabling the `tbc` (TelcoBoundaryClock) test mode on the
netdevsim Kind cluster. This branch builds on `ts2phc_failure_netdevsim`.

## Why this work started

`tbc` mode had never run (and could never run) on the netdevsim environment:

- Every spec failed at discovery: the graph solver printed
  `Solution for TBC problem does not exists`, so `PtpConfigTelcoBC` errored with
  "no T-BC solution found" and the whole suite died in `BeforeEach`.
- The TBC topology problem requires the T-BC itself on a **3-port WPC NIC**
  (receiver + two transmitters) fed by a **WPC T-GM on a different node**, and
  the cluster only had one WPC NIC: worker1's 2-port ens1f0/ens1f1.
- Even with the missing ports, `tbc` was excluded from every mode list that
  gates gnss-sim deployment and the L2 WPC overlay.

## What this branch does

| Commit | Change |
|---|---|
| `f88df7ea` | Topology: `configpair.sh` gains a `wpc2` argument; worker2 nic1 (ens3f0/ens3f1/ens3f2) becomes a 3-port WPC NIC, third port linked to new worker3 port ens8f0 |
| `9c5de07a` | L2 overlay sets `GnssDevice` only on the gnss-sim-fed GM ports so the solver cannot anchor the T-GM on the T-BC node |
| `de30dcadb` | run-tests.sh/run-on-vm.sh recognize `tbc` as a WPC T-GM mode (gnss-sim deploy, `GNSS_SIM_WPC_IFACES`, default mode list) |
| `810db95f` | testconfig's own `isTelcoGMMode` gate includes TelcoBoundaryClock (second gating list, found empirically) |
| `6b8c451` | Refactor: split problem statements from solving so tests can solve one problem |
| `d9f1318` | Unit tests: TBC problem solves with the intended port roles on the modeled topology; unsolvable on the pre-change topology |
| `bc99192` | Registry CA into `/etc/containers/certs.d` (fixes `podman system service` stale-CA push failures) |
| `999de54` | Fix vendored l2discovery-lib retry state corruption (see below) |

### Verified working

- All seven point-to-point links TCPDUMP-verified (including the new ens8f0<->ens3f2 pair)
- L2 discovery produces a clean 7-pair LAN map even when the first-read retry fires
- TBC solver solution is the intended one: receiver=ens3f0, transmitters=ens3f1/ens3f2,
  local T-GM anchor=ens1f0, sibling=ens1f1
- `discoverySuccess`, `test-wpc-tbc` + `test-wpc-grandmaster` deployed
- The T-BC receiver ptp4l (tbc-tr, ens3f0) syncs to the local WPC T-GM:
  `state s2, master offset ~-220ns`. This is the first time the receive chain
  gets this far on netdevsim.

## Bugs found along the way (fixed here)

### l2discovery-lib retry corruption (the big one)

`getL2Disc` reset only `DiscoveryMap` between read attempts. When the first
attempt failed partway (a slow l2discovery pod with no `JSON_REPORT` yet —
race, not topology-related), nodes processed before the failure stayed in
`PtpIfList` and the MAC/index maps. The retry restarted its index at zero, so
the late pod's interfaces got **colliding indexes** and the graph was built
with the wrong size. Symptoms observed:

- `LANs connectivity map: [[0 2 5 9] [1 3 6 7] [4 8]]` instead of 7 clean pairs
- `NIC num: 10` instead of 14
- The solver "solving" a topology that does not exist (it picked a T-BC
  receiver sharing no link with the T-GM)

Two consecutive runs reproduced the trigger, and the corrupted maps were
compared against three clean historical runs. Fix: reset all per-attempt
bookkeeping at the top of `getL2Disc`. This bug is latent on any branch and can
scramble **any** mode's discovery; consider upstreaming to
redhat-cne/l2discovery.

### Other

- `podman system service` caches the system CA pool, so pushes against the
  regenerated registry cert fail with x509 errors after each cluster rebuild.
  `/etc/containers/certs.d/<ip>/ca.crt` is re-read per request; installed by
  `create-local-registry.sh` now.
- Two separate mode lists had to include `tbc`: `is_telco_gm_mode()` in
  run-tests.sh **and** `isTelcoGMMode()` in testconfig.go. If a new WPC-T-GM
  mode is added, both need updating — a candidate for consolidation.

## Current blocker: linuxptp-daemon T-BC runtime state machine

Everything above works, but the receiver never reaches LOCKED because the
daemon's T-BC clock never starts its process chain on worker2:

```
ProcessManager: waiting to (re)start phc2sys until OnSourceQualified cfg=ptp4l.1.config   [false]
ProcessManager: waiting to (re)start ts2phc until All(OnSourceQualified cfg=ptp4l.1.config,
                            OnProcessState source=phc2sys cfg=ptp4l.1.config state=s2)      [false]
tbc.go:637] Source LOST: ptpLost true, dpllLost false        <- continuous
dpll State s2, tsphc state s0, BC state -2, BC offset -15
```

while raw linuxptp is happily synced:

```
ptp4l[...]: [ptp4l.1.config:6] master offset -220 s2 freq -252 path delay 693
```

`SourceQualified` comes from the new `tbc_source_qualification.go` state machine
in linuxptp-daemon main (`TBC.isSourceLostBC` → `ptpSource.state.Qualified()`).
The qualification observes the ptp4l port selection and policy, and applies
hardware pin routing (`ConfigureSourceQualification`/`apply`) — the e810
`interconnections` plugin path. On netdevsim the mock PHC has no real pins, and
something in that chain never qualifies.

## Next steps

1. **Debug the qualification path in linuxptp-daemon** (github.com/
   k8snetworkplumbingwg/linuxptp-daemon, main):
   - why `ObserveSource`/`utils.QualificationState` never reports qualified
     despite port ens3f0 being SLAVE and servo s2
   - check what `apply()` writes (pin config via pmc/phc_ctl?) and whether it
     fails silently against the mock PHC
   - feedback loop: `ptp-tools/Dockerfile.lptpd` builds from a clone of
     linuxptp-daemon main; iterating requires patching that clone (or pointing
     the Dockerfile at a fork) and rebuilding `test:lptpd` (~10 min per cycle)
2. **Possibly extend the netdevsim mock** if the daemon genuinely needs a pin:
   the DKMS tree lives at `/usr/src/netdevsim-6.9.5` on the VM
   (`ptp/ptp_mock.c`, `netdevsim/dpll.c`); it is not in this repo.
3. **Re-validate sibling modes after the topology change** (the solver space
   grew by two ports): at minimum `bc` (47 specs passed pre-change on the old
   map), `tgm` (6/6 focused), `tgmbc`, ideally the full default matrix.
4. **T-BC delayed PPS test**: `T-BC goes FREERUN when PHC PPS is delayed past
   the ts2phc poll window and recovers` still never executed (needs #1 first).
   The `fakepci`-detection fix for its helpers is already on the base branch.

## Related netdevsim tech-debt (tracked separately, for context)

From the ts2phc_failure_netdevsim investigation, still open:

- Couple extts-disable to the paired DPLL `UNLOCKED` in the mock (netlink getter
  gate; keep the sysfs knob owned by gnss-sim) — prerequisite for re-adding the
  PPS-input-loss tests (revert `d86ddd86` on the base branch... it was folded
  away in the history rewrite; restore from the
  `backup-ts2phc-original` local branch)
- Model inter-card perout->extts PPS distribution (`mock_phc_enable` returns
  `-EOPNOTSUPP` for PEROUT) + `wpc=1` on downstream cards — enables a true
  multi-card cascade T-BC story
- Optional: ts2phc pulse-loss detection in the linuxptp 4.4-based RPM for
  hardware fidelity at the ts2phc layer

## Environment / session notes

- VM cluster is left in tbc mode with test-wpc-tbc + test-wpc-grandmaster
  deployed; manual l2discovery test pods cleaned up
- Pre-existing, unrelated unit test failures exist in
  `test/pkg/testconfig` (`TestGetDesiredConfig`, `TestGetFullDiscoveredConfig`)
  — they fail at the branch point `55a4cac3` too, before any of this work
- The stale-CA podman fix (`bc99192`) is generally useful and could be
  cherry-picked to the base branch if desired
