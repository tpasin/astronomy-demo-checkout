# RCA Runbook: [Checkout] Frontend sustained error rate >20%

**Alert ID:** `e867f1b4-ac5e-4177-88d1-de0b4a6ba044`
**Priority:** P2
**Application:** `astronomy-demo` / `frontend`
**PR:** https://github.com/tpasin/astronomy-demo-checkout/pull/2
**Branch:** `fix/alert-astronomy-demo-e867f1b4`
**Date:** 2026-08-27
**Status:** Fixed — reviewed and approved by a human engineer before publishing.

## Alert Description

Frontend error rate (ERROR/total logs ratio) sustained at ~23-24% for 24h+ during the product-catalog checkout incident. Fires when the ERROR log ratio in `astronomy-demo/frontend` exceeds 20% over a 30-minute window. Baseline healthy rate is <5%. Sustained >20% indicates active systemic failures (product NOT_FOUND, gRPC drops, or payment errors).

## Signal

The alert monitors the ratio of ERROR-severity logs to total logs in the `astronomy-demo/frontend` subsystem over a 30-minute rolling window. Under normal operation the frontend emits almost no ERROR logs (baseline <5%). During the incident the ratio climbed to ~23-24% and held for over 24 hours because multiple independent failure modes were each contributing ERROR logs on every affected request path:

| Request path | Failure mode | Error type |
|---|---|---|
| `/api/products/*`, `/api/checkout`, `/api/recommendations` | Product catalog race condition | gRPC `NOT_FOUND`, gRPC `INTERNAL` (panic) |
| `/` (home), `/product/*` | Ad service nil-pointer / empty-list panic | HTTP 500 (recovered panic) |
| All pages with ads | gRPC `UNAVAILABLE` on dead subchannels | gRPC `UNAVAILABLE` |
| `/api/checkout` | Shipping service startup crash | gRPC `UNAVAILABLE` (no shipping quote) |
| `/api/checkout` | Payment NaN/bigint crash | gRPC `INTERNAL` |
| Packaging info fetch | Bare `host:port` misread as URL scheme | `unsupported protocol scheme` |
| `/api/checkout` | Currency conversion ignoring deadline | gRPC `DEADLINE_EXCEEDED` |

## Root Causes

### 1. Product Catalog Race Condition (P1 — primary driver)

**Symptom:** `NOT_FOUND: Product Not Found` errors in frontend when valid product IDs are requested during checkout. Also gRPC `INTERNAL` from index-out-of-range panics.

**Root cause:** `GetProduct()` in `src/productcatalogservice/product_catalog.go` called `parseCatalog()` three times per loop iteration:

```go
// BUG: parseCatalog() called 3x per iteration — race condition
for i := 0; i < len(p.parseCatalog()); i++ {     // call 1: loop bound
    if req.Id == p.parseCatalog()[i].Id {          // call 2: field access
        found = p.parseCatalog()[i]                 // call 3: assignment
    }
}
```

When `reloadCatalog` was enabled (via `SIGUSR1`), each `parseCatalog()` call could trigger `loadCatalog()`, which replaces `p.catalog.Products` under a mutex. Between calls within a single loop iteration, the slice could change length or content, causing:
- Products to not be found (false `NOT_FOUND`).
- Index out-of-bounds panics surfaced as gRPC `INTERNAL`.
- Amplified catalog loads to 2N+1 per request.

Additionally, `loadCatalogFromAlloyDB()` truncated and reused the existing backing array (`catalog.Products = catalog.Products[:0]`), so readers holding a snapshot of the previous slice saw entries being mutated in place during a reload. A mid-loop scan failure could also publish a partial catalog.

The `reloadCatalog` flag was written in the signal handler without holding the catalog mutex, racing with `parseCatalog()` reads.

**Fix:**
- `GetProduct()` takes a single catalog snapshot (`products := p.parseCatalog()`) and returns on first match.
- `SearchProducts()` also takes a single snapshot.
- `parseCatalog()` acquires `catalogMutex` for a consistent read, releases it before calling `loadCatalogFn()` (which acquires the mutex internally), then re-acquires to return the result.
- `loadCatalogFromAlloyDB()` builds a fresh slice and assigns it atomically at the end, so readers holding the previous snapshot are unaffected and a mid-loop failure does not publish a partial catalog.
- The signal handler protects the `reloadCatalog` write with `catalogMutex`.
- `loadCatalogFn` is a package-level variable indirection so tests can substitute a loader.

**Files:** `src/productcatalogservice/product_catalog.go`, `src/productcatalogservice/catalog_loader.go`, `src/productcatalogservice/server.go`

### 2. Frontend Ad Service Panics (P1)

**Symptom:** HTTP 500 (recovered panic) on every home and product page render when the ad service was unavailable or returned an empty ad list.

**Root cause:** Two bugs in `src/frontend/rpc.go` and `src/frontend/handlers.go`:

1. `getAd()` called `resp.GetAds()` before checking the gRPC error. When the ad service returned an error (`UNAVAILABLE`, deadline exceeded), the generated client returns a nil `resp`. The proto getter tolerates a nil receiver today, but `errors.Wrap(nil, ...)` returns nil even when `err` is non-nil, so the error was silently discarded and the caller received `(nil_ads, nil_error)`.

2. `chooseAd()` called `rand.Intn(len(ads))` without guarding against an empty ad list. `rand.Intn(0)` panics with "invalid argument to Intn". The panic is recovered by the HTTP framework as a 500 with an ERROR log. `chooseAd` is called on every home and product page render.

**Fix:**
- `getAd()` checks `err` before accessing `resp`; returns `nil` on error.
- `chooseAd()` returns `nil` when the ad list is empty.

**Files:** `src/frontend/rpc.go`, `src/frontend/handlers.go`

### 3. gRPC Connection Instability (P2)

**Symptom:** `UNAVAILABLE` surges between frontend/checkout and downstream services when a subchannel died silently (conntrack timeout, node/pod rotation, LB idle reap).

**Root cause:** `mustConnGRPC()` in `src/frontend/main.go`, `src/checkoutservice/main.go`, and `src/productcatalogservice/server.go` created connections with no keepalive configuration. A dead subchannel was only discovered by the next RPC, which failed `UNAVAILABLE`. The handlers have no retry, so every failure became a 5xx and an ERROR log.

The shipping service (`src/shippingservice/main.go`) additionally used the deprecated blocking `grpc.DialContext` with `grpc.WithBlock()` and `grpc.WithInsecure()`, combined with a 3-second timeout context. If the OTel collector was not reachable within 3 seconds, the service panicked on startup, crashing the shipping service and breaking every checkout that requires a shipping quote.

**Fix:** All four Go services now use `grpc.NewClient` (non-blocking, lazy connection) with `grpcClientKeepalive()`:

```go
func grpcClientKeepalive() keepalive.ClientParameters {
    return keepalive.ClientParameters{
        Time:                5 * time.Minute,
        Timeout:             20 * time.Second,
        PermitWithoutStream: false,
    }
}
```

The parameters stay within the default server `EnforcementPolicy.MinTime` (5 minutes in both grpc-go and grpc-java). `PermitWithoutStream` is false because default server policies strike pings sent with no active stream, and three strikes earn `GOOWAY(too_many_pings)`, which tears down the connection and reproduces the `UNAVAILABLE` errors the keepalive is meant to prevent. Probing more aggressively requires setting a matching `EnforcementPolicy` on all downstream servers first.

The shipping service also switched from `grpc.WithInsecure()` to `grpc.WithTransportCredentials(insecure.NewCredentials())` and added `grpc.WithStatsHandler(otelgrpc.NewClientHandler())`.

**Files:** `src/frontend/main.go`, `src/checkoutservice/main.go`, `src/productcatalogservice/server.go`, `src/shippingservice/main.go`

### 4. Payment Service NaN/bigint Errors (P1)

**Symptom:** `invalid input syntax for type bigint: "NaN"` errors in the payment service when upstream currency conversion produced NaN values.

**Root cause:** `charge()` in `src/paymentservice/charge.js` did not validate `amount.units` and `amount.nanos` before use, allowing NaN, Infinity, and negative values to propagate downstream.

**Fix:** Added `parseAmountField()` which normalizes a Money amount field to a non-negative integer. It accounts for the proto loader's `longs: String` configuration, so the int64 `Money.units` arrives as a string while the int32 `Money.nanos` arrives as a number. Anything else (NaN, Infinity, negative, non-numeric) yields NaN, and `charge()` rejects it:

```javascript
function parseAmountField (value) {
  if (typeof value === 'number') {
    return Number.isInteger(value) && value >= 0 ? value : NaN;
  }
  if (typeof value === 'string' && /^[0-9]+$/.test(value)) {
    return Number(value);
  }
  return NaN;
}
```

**Files:** `src/paymentservice/charge.js`, `src/paymentservice/package.json`, `src/paymentservice/test/charge.test.js`

### 5. Frontend Service URL Handling (P2)

**Symptom:** `unsupported protocol scheme` errors for the packaging info and shopping assistant HTTP calls. 100% failure rate for the affected dependency.

**Root cause:** Bare `host:port` addresses (e.g., `PACKAGING_SERVICE_URL="packaging:8080"`) were concatenated directly into `http.Get()` / `http.NewRequest()`. `url.Parse` reads the host as the URL scheme, so every request failed before opening a socket. Error messages also leaked credentials from operator-supplied addresses through `renderHTTPError` to the browser, and request-supplied path segments were not escaped.

**Fix:** New `src/frontend/serviceurl.go` provides:
- `serviceBaseURL()`: normalizes bare `host:port` to `http://`, validates scheme is `http`/`https`, requires a non-empty host.
- `serviceURL()`: appends percent-encoded path segments, rejects dot segments (`""`, `"."`, `".."`) that would climb out of the base path.
- `redactAddr()` / `redactURL()`: mask the entire userinfo component (username and password) in error messages, since `url.URL.Redacted` only masks the password and many schemes carry the secret as the username.

`httpGetPackagingInfo()` and `chatBotHandler()` now use these helpers instead of raw string concatenation.

**Files:** `src/frontend/serviceurl.go`, `src/frontend/packaging_info.go`, `src/frontend/handlers.go`

### 6. Checkout Service Context and Error Propagation (contributing factor)

**Symptom:** Currency conversion calls could hang indefinitely, cascading timeouts to checkout. Error messages dropped the underlying cause and used user-supplied values as format strings.

**Root cause:** `convertCurrency()` in `src/checkoutservice/main.go` used `context.TODO()` instead of the request context, dropping deadlines and cancellation. `PlaceOrder()` used `status.Errorf(codes.Internal, err.Error())`, turning any `%` in user-supplied values (product IDs, currency codes) into a bogus verb. `prepOrderItems` error messages dropped the underlying error.

**Fix:**
- `convertCurrency()` propagates the request `ctx`.
- `PlaceOrder()` uses `status.Error` instead of `status.Errorf`.
- `prepOrderItems` error messages include the underlying error via `%+v`.

**Files:** `src/checkoutservice/main.go`

## Test Evidence

All tests were run during development and pass on the branch:

- **productcatalogservice** (`go test -race`):
  - `TestGetProductSingleCatalogSnapshot`: fails with index-out-of-range panic on the old lookup, passes after. Verifies `GetProduct` loads the catalog exactly once.
  - `TestGetProductConcurrentSafe`: 50 goroutines x 100 iterations under concurrent reloads, no panics or errors.
  - `TestGetProductConsistentSnapshot`: 200 sequential lookups all find the product.
  - `TestGRPCClientKeepalive` / `TestGRPCClientKeepaliveRejectsKnownRegressions`: keepalive config is safe and rejects known-bad configs.

- **frontend** (`go test -race`):
  - `TestGetAdReturnsErrorOnGRPCFailure`: returns error instead of panicking when ad service is UNAVAILABLE.
  - `TestChooseAdReturnsNilOnEmptyAds`: does not panic on empty ad list.
  - `TestChooseAdReturnsNilOnGRPCError`: full path returns nil when ad service is unavailable.
  - `TestServiceURLAcceptsSchemelessAddress`: bare `host:port` resolves to valid `http://` URL.
  - `TestServiceURLRejectsUnusableAddresses`: empty, non-http schemes, CRLF injection all rejected.
  - `TestServiceURLErrorsDoNotLeakCredentials` / `TestRedactAddrMasksWholeUserinfo`: credentials are masked in error messages.
  - `TestServiceURLRejectsDotSegments` / `TestServiceURLEscapesRequestSuppliedSegments`: path traversal prevented.
  - `TestHTTPGetPackagingInfoWithSchemelessURL`: end-to-end call path with bare `host:port`.
  - `TestHTTPGetPackagingInfoDoesNotRetargetOnHostileProductID`: hostile product ID cannot redirect the outbound call.
  - `TestCartSize`: multi-unit cart counts are correct.
  - `TestGRPCClientKeepalive` / `TestGRPCClientKeepaliveRejectsKnownRegressions`.

- **checkoutservice** (`go test -race`):
  - `TestGRPCClientKeepalive` / `TestGRPCClientKeepaliveRejectsKnownRegressions`.
  - `TestMustConnGRPCDoesNotBlockOnUnreachableTarget`: verifies non-blocking `grpc.NewClient`.

- **shippingservice** (`go test -race`):
  - 5 new tests including keepalive validation and non-blocking connection test.

- **paymentservice** (`npm test`):
  - 9 tests pass: valid charge, string-encoded int64 units, negative units, NaN units, NaN nanos, Infinity units, negative units, missing amount, non-numeric units. 6 of these fail without the validation.

## Reviewer Note

The reviewer noted that `frontend renderHTTPError` renders `%+v` of the error into the user-facing error page, so downstream addresses and gRPC statuses reach the browser. This predates this branch, and redacting it would remove the error detail the alert is built on, so it was left alone and called out for a separate decision.

## Runbook: Triage a Recurrence

If the alert fires again, follow these steps in order:

### Step 1: Check Coralogix alert context
Look for related alerts that may indicate which failure mode is active:
- Product-catalog `NOT_FOUND` failures
- gRPC `_InactiveRpcError` / `UNAVAILABLE` surges
- Payment `NaN` or `bigint` errors
- Shipping service startup crashes or restarts

### Step 2: Query frontend ERROR logs
Filter: `applicationName=astronomy-demo AND subsystemName=frontend AND severity>=ERROR`

Look for these patterns:
| Log pattern | Points to |
|---|---|
| `no product with ID` | Product catalog race condition (root cause #1) |
| `index out of range` / panic stack trace | Product catalog race condition (root cause #1) |
| `failed to get ads` / nil pointer in `chooseAd` | Ad service panic (root cause #2) |
| `UNAVAILABLE` / `_InactiveRpcError` | gRPC connection instability (root cause #3) |
| `Invalid payment amount` / `NaN` | Payment validation (root cause #4) |
| `unsupported protocol scheme` | Service URL misconfiguration (root cause #5) |
| `DEADLINE_EXCEEDED` on currency conversion | Context propagation (root cause #6) |

### Step 3: Check product-catalog pods
```bash
kubectl logs -l app=productcatalogservice --tail=200 | grep -E 'panic|NOT_FOUND|index out of range'
kubectl get pods -l app=productcatalogservice
```
- If panics or restarts: verify `parseCatalog()` takes a single snapshot and `loadCatalogFromAlloyDB()` publishes a fresh slice.
- Check whether `reloadCatalog` is enabled (`SIGUSR1` was sent) and whether the signal handler holds `catalogMutex`.

### Step 4: Check ad service
```bash
kubectl logs -l app=adservice --tail=200
kubectl get pods -l app=adservice
```
- If the ad service is down or returning errors: verify `getAd()` checks `err` before `resp` and `chooseAd()` guards against empty ads.

### Step 5: Check gRPC connections
```bash
kubectl logs -l app=frontend --tail=500 | grep -E 'UNAVAILABLE|_InactiveRpcError|GOAWAY'
```
- If `UNAVAILABLE` surges: verify `grpcClientKeepalive()` is present in `mustConnGRPC()` with `Time: 5m, Timeout: 20s, PermitWithoutStream: false`.
- If `GOAWAY(too_many_pings)`: the keepalive `Time` is below the server `EnforcementPolicy.MinTime` or `PermitWithoutStream` is true. Check all downstream servers.

### Step 6: Check shipping service
```bash
kubectl logs -l app=shippingservice --tail=200
kubectl get pods -l app=shippingservice
```
- If the shipping service is crash-looping: verify it uses `grpc.NewClient` (non-blocking) and not `grpc.DialContext` with `WithBlock()`.

### Step 7: Check payment service
```bash
kubectl logs -l app=paymentservice --tail=200 | grep -E 'NaN|bigint|Invalid payment'
```
- If NaN/bigint errors: verify `parseAmountField()` validation is present in `charge()`.

### Step 8: Check service URL configuration
```bash
kubectl exec deploy/frontend -- env | grep -E 'PACKAGING_SERVICE_URL|SHOPPING_ASSISTANT_SERVICE_ADDR'
```
- If addresses are bare `host:port`: verify `serviceBaseURL()` / `serviceURL()` are used instead of raw concatenation.

### Step 9: Mitigation
If a root cause is confirmed and a hotfix is needed:
1. The product catalog race can be mitigated by disabling reload: `kill -SIGUSR2 <pid>` (sets `reloadCatalog = false`).
2. The ad service panic can be mitigated by restarting the ad service or scaling it up.
3. gRPC instability can be mitigated by restarting the affected pods to re-establish connections.
4. Payment errors can be mitigated by ensuring upstream currency conversion does not produce NaN values.

### Step 10: Escalation
If the root cause is not one of the six documented above, escalate to the on-call engineer and open a new investigation. Capture the frontend ERROR log samples, the Coralogix alert context, and the pod states before making any changes.
