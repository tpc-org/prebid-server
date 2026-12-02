# tpc-org/prebid-server — fork notes

This file documents fork-specific conventions and is intentionally not in
upstream prebid/prebid-server. **Do not include this file in any upstream PR.**

## What this fork contains beyond upstream

Fork-only files and directories:

- `FORK_NOTES.md` — this file
- `.gitattributes` — marks fork-only files as `export-ignore`
- `scripts/check-upstream-pr-scope.sh` — pre-flight check for upstream PR branches
- `scripts/check-release-source.sh` and `scripts/test-release-source.sh` — release source checks
- `adapters/tpc/` — TPC stub bidder (see "Custom adapters")
- `modules/tpc/activitylog/`, `modules/tpc/paramfanout/`, `modules/tpc/profanityfilter/` — TPC hook modules (see "Custom hook modules")
- the fork edit to `config/structlog.go` (see "Upstream files with fork edits")
- `.github/workflows/release-package.yml` — builds the pinned release package (image, source, manifest) from an approved `master` revision in CI (see "Deploy mechanism")
- `static/bidder-info/rt.yaml`, `config/tpc_rt_alias_test.go`, `adapters/rubicon/tpc_rt_alias_test.go` — the `rt` alias of Magnite's adapter (see "Bidder aliases")

## Bidder aliases

A partner that sells through someone else's exchange account gets an
**alias** of that exchange's adapter, not a copy. PBS builds an alias with
the parent's code but the alias's own configuration, so it runs the upstream
adapter unchanged and needs no syncing of its own.

- **`rt`** (RichTraffic, HOL-175): alias of `rubicon` (Magnite).
  RichTraffic's XAPI credentials go in `adapters.rt.xapi` (pbs-settings'
  `pbs.yaml`). A TPC-owned Magnite connection would use `adapters.rubicon.xapi`.
  The two never share credentials.
  - `rt.yaml` sets its own placeholder `xapi` and `endpoint` on purpose. An
    alias with no `xapi` block inherits the parent's file values, and
    `rt` must never pick up `rubicon`'s.
  - Bidder params (`accountId`, `siteId`, `zoneId`) are validated against
    rubicon's schema. Requests and responses use the seat `rt`.
  - Ships `disabled: true`. Enabling it (pbs-settings, after the image is in
    both regions) needs `disabled: false`, the `endpoint` and the
    credentials, in the same release.
  - **Endpoint (decided 2026-11-28, Martin):** one endpoint for both
    regions, `https://exapi-us-east.rubiconproject.com/a/api/exchange`.
    Both regions release the same `pbs.yaml`, and PBS has no per-region
    input. Frankfurt calls cost about 90ms extra round trip.
  - **Fallback if Magnite requires regional endpoints, or Frankfurt times
    out:** keep the one `rt` seat and override its endpoint per host with
    PBS's environment override, `PBS_ADAPTERS_RT_ENDPOINT`. Set it to
    `https://exapi-eu.rubiconproject.com/a/api/exchange` when the Frankfurt
    `prebid-go` container starts (the image release tooling's `activate`
    step, approved per region). The key must also exist in `pbs.yaml`,
    since viper only overrides keys it knows. No PBS code change. Don't
    split into `rt-us`/`rt-eu` aliases: with shared Stored Imps every
    auction would call both, unless a region-routing hook were added, and
    per-region reporting already comes from each region's own logs.
  - **Staying in sync:** `tpc_rt_alias_test.go` in `config/` and
    `adapters/rubicon/` checks that `rt` stays an alias of `rubicon`, keeps
    separate credentials and authenticates with them. These run in the
    `Validate` workflow on every PR, upstream syncs included, so an upstream
    change that breaks the alias fails the sync PR. If upstream renames or
    replaces the rubicon adapter, update `aliasOf`, not a copy.

TPC-specific adapters live under `adapters/tpc*`, and TPC-specific hook
modules live under `modules/tpc/*`, per the conventions below.

## Custom adapters

Custom adapters built specifically for TPC live alongside upstream adapters in
`adapters/<bidder>/`, but follow a strict naming convention to mark them as
fork-only.

**Naming:** TPC-only adapters are prefixed with `tpc` — e.g. `adapters/tpc/`
(the tpc-adapter-parity stub bidder, used to give the Mobile SDK path
equivalent behavior to what `tpcBidAdapter.js` does client-side on desktop
— see `docs/architecture/aws-resources.md`'s Prebid Cache section and
`docs/integration/mobile-sdk-integration.md` in `tpc-org/docs`). The
prefix makes divergence from upstream visually obvious in directory
listings and greppable in scripts.

**Do not include `adapters/tpc*` directories in any upstream PR.**

If a fix to an upstream adapter (e.g. `adapters/adform/`) is suitable for
upstream contribution, follow the "Upstream PR workflow" below.

## Custom hook modules

Same convention, one level down: TPC-only PBS hook modules live under
`modules/tpc/<module-name>/`, registered under vendor `"tpc"` in
`modules/builder.go`'s `builders()` map — e.g. `modules/tpc/profanityfilter/`
(rejects an auction before any bidder is called if the AI-chat conversation
text contains a banned word; see `docs/architecture/profanity-filter.md`
in `tpc-org/docs`).

`modules/tpc/activitylog/` also changes the request bidders receive, in two
places, both as ChangeSet mutations at the processed-auction stage:

- it adds `device.geo.country` from its GeoIP lookup when the caller sent
  none (HOL-144, `geo.go`);
- it clears a `device.ip` / `device.ua` that upstream's `setIPImplicitly` /
  `setUAImplicitly` filled from the HTTP request when those are a known
  forwarder's own address and HTTP client (HOL-191, `enduser.go`
  `forwarderFill`). A server-to-server caller that sends no device (the
  dsp-connector relaying Gravity, 2026-11-30) otherwise has every bidder
  told that the user sits at our server, with a Go HTTP client for a
  browser and our server's country. Needs `ivt_dir` (the forwarder list);
  without it nothing is cleared. The activity line's `u` object still
  describes the request as it arrived and adds `drop: ip|ua|ip,ua`.

**Do not include `modules/tpc/*` directories in any upstream PR.** The
one-line registration entry added to `modules/builder.go` for each such
module is also fork-only in intent, even though `builder.go` itself is an
upstream file — `scripts/check-upstream-pr-scope.sh` flags the whole
`modules/tpc` path, but can't detect a partial in-file diff inside
`builder.go` itself, so double-check that file's diff by eye before
including it in any upstream branch.

## Upstream files with fork edits

- `config/structlog.go` (2026-10-31) — the startup config dump redacted only
  names containing `password`, so `adapters[*].extra_info` (which carries
  Thrad/thradx/Gravity/Imprezia API keys in this fork) and any `*_secret`,
  `*_token`, `*_key` field were printed in plain text. The blocklist now
  redacts those too; `TestCredentialsRedacted` locks it in. This is a genuine
  upstream issue (`app_secret`, `recaptcha_secret`, `override_token`,
  `client_key`), so it could go upstream — but not with the fork-specific
  comment as-is.
- **Secondary bidders** (2026-11-24, prebid/prebid-server#2620, mirrors
  PBS-Java #4331) — `exchange/exchange.go` (`getAllBids`, `waitTracker`,
  `resolveSecondaryBidders`, panic path keeps the bidder name),
  `exchange/bidder.go` (`extraBidderRespInfo.madeRequests`),
  `config/account.go` (`auction.secondary_bidders`),
  `openrtb_ext/request.go` (`ext.prebid.secondarybidders`, request replaces
  account), tests in `exchange/secondary_bidders_test.go`. The auction stops
  waiting once every primary bidder has answered, and an outstanding
  secondary gets the warning "secondary bidder timed out, auction proceeded"
  plus a 101 timeout non-bid. One deliberate difference from Java: a primary
  that made no outbound request (our `tpc` stub) never ends the wait, so
  Stored Imps with only the stub plus a secondary still hear the secondary.
  Configure per site in a pbs-settings auction Stored Request:
  `ext.prebid.secondarybidders: ["kontext"]`. Upstreamable as a feature PR
  (generic; no fork names in the code).

## Upstream PR workflow

When contributing a fix or improvement to prebid/prebid-server upstream:

```bash
# 1. Branch from upstream/master, NOT from fork master
git fetch upstream
git checkout -b upstream-pr/<short-description> upstream/master

# 2. Cherry-pick or hand-apply ONLY the file(s) you want to contribute
git checkout master -- <path/to/file>
git add <path/to/file>
git commit -m "Adapter: clear description per upstream conventions"

# 3. Verify the branch contains nothing fork-only
./scripts/check-upstream-pr-scope.sh

# 4. Push and open PR from tpc-org/prebid-server@<branch> to prebid/prebid-server@master
git push origin upstream-pr/<short-description>
```

**Never PR from fork master directly to upstream master.** That's how
fork-only files leak into upstream PRs (which the script in step 3
will catch).

## Pulling upstream changes into this fork

The opposite direction from the workflow above. Full procedure,
including a real production incident from the 2026-08-18 sync (a new
upstream bidder-info file with an unresolved config placeholder crashed
both PBS regions — `go build`/`go test` passing gave false confidence,
since neither exercises PBS's own startup config validation) is in
`tpc-org/docs`'s `runbooks/upstream-sync.md` — **read it before
syncing**, especially the step that boots the real binary against real
config before deploying, and the note on not naively re-`git merge`ing
a branch after reverting its earlier merge (silently drops content —
revert-the-revert + cherry-pick instead).

## How this fork relates to the rest of the TPC stack
tpc-org/prebid-server (this fork — the Go source)
│ pinned image released per region (release-uploads + deploy.py)
▼
deploy.py prepare / activate swaps the container
│
▼
Docker container 'prebid-go' on each EC2 (us-east-1, eu-central-1)
▲
│ bind-mounted at runtime
│
tpc-org/pbs-settings (runtime config — pbs.yaml, stored imps,
stored requests, deploy.sh)
PBS runtime config is **not** in this repo. It lives in `tpc-org/pbs-settings`
and is released per region through its own trusted release tooling (see
its `CLAUDE.md` and `scripts/README.md`). An ordinary settings push no
longer installs `deploy.sh`.

Companion repos:
- **tpc-org/Prebid.js** — fork of `prebid/Prebid.js` (client-side library)
- **tpc-org/pbs-settings** — PBS runtime config + deploy.sh + post-receive hooks
- **tpc-org/prebid-deployments** — per-client bundle pipeline (CI/CD, client configs)
- **tpc-org/docs** — architecture overview and publisher integration docs

## Deploy mechanism

**Do not `git push production` (or `us-east` / `eu-central`) from this
repo.** Since November 2026, PBS images are released as an uploaded, pinned
image, one region at a time with a separate approval for each. A push to a
deploy remote's `main` still triggers the old post-receive rebuild on the
host, which would replace the released image with one built from git on the
host, outside the release checks.

Release outline (exact commands live with the release owner). Steps 1–3's
build and packaging run in CI: dispatch **Release package (pinned PBS image)**
(`.github/workflows/release-package.yml`) with the approved revision and use
its artifact (`image.tar.gz`, `source.tar.gz`, `manifest.json`):

1. Merge to `master`. Build from a **clean clone** at the merge commit:
   `docker buildx build --platform linux/amd64 --load --build-arg TEST=false
   --build-arg REVISION=<full sha> --build-arg VERSION=<git describe>`.
   `scripts/check-release-source.sh <sha>` must pass on the packaged source.
2. Smoke-test the image locally with `--network none` (`/status` and
   `/version` return 200, plus any feature check).
3. Package the image archive, source archive, manifest, `deploy.py` and
   `probe.py` into the host's release-uploads directory. Then run
   `deploy.py self-test` and `deploy.py prepare` (network-isolated startup;
   production unchanged).
4. `deploy.py activate` swaps the container and keeps
   `prebid-go-rollback-<release>` for rollback. Verify, observe, then repeat
   for the other region.
5. Afterwards, bring the hosts' git deploy refs up to date **without
   triggering the hook**. Push the commit to a non-`main` branch (the hook
   skips it), move `main` on the host with `git update-ref`, then delete
   the temporary branch.

**A region with two hosts (Virginia, HOL-177).** Steps 3–5 run per host,
one host at a time, and the region is done only when both hosts are. Host
targets, ssh aliases and instance ids are in pbs-settings `hosts/pbs-hosts.sh`
(`use1b` = host B, then `use1` = host A).
- **By hand:** `hosts/pbs-drain.sh drain use1b`, then upload, `self-test`,
  `prepare` and `activate` on host B. Verify host B directly, since the ALB
  sends it nothing while drained. Then `hosts/pbs-drain.sh undrain use1b`.
  Repeat for `use1`, then Frankfurt (one host, no drain).
- **Brain buttons:** once `TPC_BRAIN_PBS_REMOTE_USE1B` is set (brain#64),
  the Virginia click runs every phase on host B, then on host A, and stops
  on the first failure. The brain does not drain; each host's restart is a
  brief blip for its share of traffic.
- **Step 5 per host:** each host has its own bare repo. Sync both refs
  (pbs-settings remote `us-east-b` for host B).
- **Both Virginia hosts must run the same image** once the release
  finishes. Check both containers' revision labels.

Regions can intentionally run different images during a rollout. Check the
running container's `org.opencontainers.image.revision` label, not the git
ref, to see what is live.

The local `master` vs remote `main` naming is unchanged: the bare repos on
the hosts use `main`.

## Docker build — IMPORTANT

The Dockerfile runs upstream's `validate.sh` test suite during build:

```dockerfile
ARG TEST="true"
RUN if [ "$TEST" != "false" ]; then ./validate.sh ; fi
```

Setting `TEST=true` (the default) means every deploy runs the full
upstream test suite. **This is flaky on the upstream codebase** — at
least one test in `endpoints/openrtb2` times out at 3 minutes
intermittently, causing the build to abort and the container to fail
to start.

The deploy.sh in pbs-settings sets `--build-arg TEST=false` for exactly
this reason:

```bash
docker build --build-arg TEST=false -t ...
```

Upstream tests pass elsewhere (their own CI). Skipping during your
deploy doesn't reduce safety since you're not modifying prebid-server
code (only adapters and config), and upstream already vetted master.

## PBS runtime config — Stored Imp vs Stored Request

The naming is genuinely confusing. PBS uses the same JSON key (`storedrequest`)
for two different concepts:

| Where it appears in OpenRTB request    | PBS treats as | Files looked up in |
|-----------------------------------------|---------------|---------------------|
| `imp[].ext.prebid.storedrequest.id`     | Stored Imp    | `stored_imps/`      |
| `ext.prebid.storedrequest.id` (root)    | Stored Request| `stored_requests/`  |

**Stored Imp** holds per-impression config — bidder params, sizes, banner format.
The file content is merged directly into the corresponding `imp` object.

**Stored Request** holds auction-level config — currency, targeting, cache.
The file content is merged into the top-level request `ext.prebid` block.

A typical Path C production pattern uses both:
- Per-placement Stored Imp (e.g. `sayhola-60b4e117.json`) under `stored_imps/<client>/`
- Per-client Stored Request (e.g. `sayhola-auction-cafc718f.json`) under `stored_requests/<client>/`

The client-side bundle references both:
```js
ortb2Imp: { ext: { prebid: { storedrequest: { id: 'sayhola-60b4e117' } } } }     // per imp
ortb2:    { ext: { prebid: { storedrequest: { id: 'sayhola-auction-cafc718f' } } } }  // top
```

See tpc-org/pbs-settings for the file layout and the file content schemas
for each type.

### PBS file fetcher is NON-RECURSIVE

The filesystem backend in PBS reads `<configured-dir>/*.json` only —
files in subdirectories are ignored. This is why pbs-settings keeps
per-client subdirs in the repo (for organisation) but flattens them
at release time (its release tooling rebuilds the flat inventory).

If you add files manually on the EC2 host, put them flat in
`/var/www/pbs/config/stored_requests/` or `/var/www/pbs/config/stored_imps/`,
not in client subdirectories.

### `cache.vastxml` gotcha — banner placements

PBS supports server-side bid caching via Prebid Cache (a separate
service). Since 2026-07-28, the pbs.yaml in this deployment configures a cache
endpoint (`cache:` `127.0.0.1:2424`, `external_cache:`
`https://pbs.tpcsrv.com/cache`) for the Mobile SDK and video.

**Do not include `ext.prebid.cache.vastxml` in a Stored Request used
for banner placements.** With no cache endpoint configured, PBS will
silently strip the banner `adm` (markup) from the response. Bid
metadata returns (cpm, size, creativeId) but the ad won't render.

This was discovered during sayhola Path C migration. A cache endpoint has
since been added to pbs.yaml (2026-07-28) and banner was retired
(2026-10-21), so revisit whether this restriction still applies.

## Build and test

Standard upstream commands work:

```bash
# Single test file
go test github.com/prebid/prebid-server/v4/exchange

# Full validation (warning: slow, occasionally flaky)
./validate.sh

# Race detection on TestRace.* only
./validate.sh --race 5

# Format
make format

# Coverage HTML
./scripts/coverage.sh --html
```

Adapter-specific tests live at `adapters/<bidder>/<bidder>_test.go` and
use the `adapterstest.RunJSONBidderTest` framework. Golden-file test
cases are JSON files in `adapters/<bidder>/<bidder>test/`.

## Working with this fork

To add a new TPC-specific PBS adapter:

1. Create `adapters/tpc<vendor>/` with the standard PBS adapter files:
   - `tpc<vendor>.go` — implements `adapters.Bidder` interface
   - `tpc<vendor>_test.go` — calls `adapterstest.RunJSONBidderTest`
   - `tpc<vendor>test/exemplary/*.json` — golden test cases
   - `static/bidder-info/tpc<vendor>.yaml` — bidder metadata
   - `static/bidder-params/tpc<vendor>.json` — JSON Schema for `imp.ext.bidder`
   - `openrtb_ext/imp_tpc<vendor>.go` — Go struct matching the schema

2. Register in two places:
   - `openrtb_ext/bidders.go` — add a `BidderTpcXxx` constant
   - `exchange/adapter_builders.go` — add the entry to `newAdapterBuilders()`

3. Update pbs.yaml in tpc-org/pbs-settings to enable the new adapter:
```yaml
   adapters:
     tpc<vendor>:
       disabled: false
```

4. Release the new binary first, through the image release outline in
   "Deploy mechanism" above (`deploy.py prepare` / `activate`), in both
   regions. Do not `git push production` from this repo.
5. Then release the config through the pbs-settings settings release, one
   region at a time with separate approval (see pbs-settings
   `scripts/README.md`), with the adapter `disabled: true`; enable it in a
   second settings release.

(Order matters: a `pbs.yaml` naming an adapter the running binary doesn't
know crashes PBS on boot, and so does a binary whose adapter needs config it
doesn't have yet. Binary first, config disabled, then enable; this caused a
us-east outage on 2026-08-21. The brain's demand card follows this order.)

## Key learnings preserved

Things we learned through painful experience that aren't obvious from
the code:

- **`docker rm` deletes the container but not the image**, so deploy.sh
  has to handle the case where the image exists but no container does.

- **`set -e` in deploy.sh** means any failure aborts. `docker stop ||
  true` is required because docker stop on a non-running container
  returns non-zero.

- **The `git` user's dubious ownership check** — modern Git refuses
  to operate on repos where the `.git` directory is owned by another
  user. Fix is `git config --global --add safe.directory <path>` as
  the affected user.

- **EC2 file permissions for git-checkout**. The `/var/www/pbs/src`
  directory must be `chown -R ec2-user:git` and `chmod -R 775` so
  that both the ec2-user (which builds) and the git user (which
  checks out from the bare repo) can write.

- **The Dockerfile's release stage uses port 8000, not 80**. The Nginx
  proxy in front of it terminates HTTPS and forwards plain HTTP to
  127.0.0.1:8000. ALB health checks go to the bare IP and hit Nginx's
  default_server block, which proxies /status to the container.
