# RCA: [Checkout] Frontend sustained error rate >20%

**Alert ID:** `e867f1b4-ac5e-4177-88d1-de0b4a6ba044`  
**Priority:** P2  
**Application:** `astronomy-demo` / `frontend`  
**PR:** https://github.com/GoogleCloudPlatform/microservices-demo/pull/3477  
**Date:** 2026-08-11

## Alert Description

Frontend error rate (ERROR/total logs ratio) sustained at ~23-24% for 24h+ during the product-catalog checkout incident. Fires when the ERROR log ratio in `astronomy-demo/frontend` exceeds 20% over a 30-minute window. Baseline healthy rate is <5%.

## Root Causes

### 1. Product Catalog Race Condition (P1 — Primary)

**Symptom:** `NOT_FOUND: Product Not Found` errors in frontend when valid product IDs are requested during checkout.

**Root Cause:** `GetProduct()` in `src/productcatalogservice/product_catalog.go` called `parseCatalog()` three times per loop iteration:
```go
// BUG: parseCatalog() called 3x per iteration — race condition
for i := 0; i < len(p.parseCatalog()); i++ {     // call 1: loop bound
    if req.Id == p.parseCatalog()[i].Id {          // call 2: field access
        found = p.parseCatalog()[i]                 // call 3: assignment
    }
}
```

When `reloadCatalog` was enabled (SIGUSR1), each `parseCatalog()` call could trigger `loadCatalog()`, which replaces `p.catalog.Products` under a mutex. Between calls, the slice could change length or content, causing:
- Products to not be found (false NOT_FOUND)
- Index out-of-bounds panics
- Stale pointer dereferences

**Fix:** Call `parseCatalog()` once, store in a local variable, iterate over the snapshot. Also added proper mutex synchronization in `parseCatalog()` to prevent data races, and protected the `reloadCatalog` write in the signal handler.

### 2. gRPC Connection Instability (P2)

**Symptom:** `_InactiveRpcError` surge (32,690 errors in 24h, ~23/min sustained) between frontend/checkout and product-catalog.

**Root Cause:** `mustConnGRPC()` in `src/frontend/main.go`, `src/checkoutservice/main.go`, and `src/productcatalogservice/server.go`:
```go
// BUG: timeout context discarded, no keepalive
_, cancel := context.WithTimeout(ctx, time.Second*3)  // _ discards context
defer cancel()
*conn, err = grpc.NewClient(addr,
    grpc.WithTransportCredentials(insecure.NewCredentials()),
    grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
    // No keepalive parameters — stale connections not detected
```

**Fix:** Use the context properly and add gRPC keepalive client parameters:
```go
grpc.WithKeepaliveParams(keepalive.ClientParameters{
    Time:                30 * time.Second,
    Timeout:             10 * time.Second,
    PermitWithoutStream: true,
}),
```

### 3. Payment NaN/bigint Data Error (P1)

**Symptom:** `invalid input syntax for type bigint: "NaN"` errors in payment service.

**Root Cause:** `charge()` in `src/paymentservice/charge.js` did not validate `amount.units` and `amount.nanos` fields, allowing `NaN` values from upstream currency conversion errors to propagate.

**Fix:** Added validation rejecting `NaN`, `Infinity`, non-numeric, and negative values:
```javascript
if (!amount || typeof amount.units !== 'number' || typeof amount.nanos !== 'number' ||
    !Number.isFinite(amount.units) || !Number.isFinite(amount.nanos) ||
    amount.units < 0 || amount.nanos < 0) {
  throw new CreditCardError('Invalid payment amount: units and nanos must be valid non-negative finite numbers');
}
```

### 4. Context Propagation Bug (contributing factor)

**Symptom:** Currency conversion calls could hang indefinitely, cascading timeouts to checkout.

**Root Cause:** `convertCurrency()` in `src/checkoutservice/main.go` used `context.TODO()` instead of the request context, dropping deadlines and cancellation.

**Fix:** Changed to use the passed `ctx` parameter.

## Related Alerts

| Alert | Priority | Status |
|-------|----------|--------|
| [Checkout] Frontend sustained error rate >20% | P2 | Fixed |
| [Checkout] Product-catalog NOT_FOUND failures (root cause) | P1 | Fixed |
| [Checkout] gRPC channel instability (_InactiveRpcError surge) | P2 | Fixed |
| [Checkout] Payment NaN/bigint data error | P1 | Fixed |
| [Checkout] Frontend /api/checkout failures | P2 | Should resolve |
| [Checkout] Checkout Failure Cascade (Flow) | P1 | Should resolve |
| [Checkout] Invalid Token Failure Cascade (Flow) | P1 | Should resolve (partially) |

## Verification

- **Go tests:** 6/6 pass with `-race` detector (including 50-goroutine concurrent test)
- **Payment tests:** 7/7 pass (NaN, Infinity, negative, missing, non-numeric, valid)
- **Compilation:** All three Go services compile cleanly
- **Security review:** No Critical/High findings; Medium findings (Infinity/negative bypass) addressed

## Runbook: If This Alert Fires Again

1. **Check Coralogix alert context** — look for related P1 alerts (Product-catalog NOT_FOUND, Payment NaN, gRPC instability)
2. **Query frontend ERROR logs** — filter `applicationName=astronomy-demo AND subsystemName=frontend AND severity>=ERROR`
3. **Check product-catalog pods** — look for panics or restarts in k8s logs
4. **Check gRPC connections** — look for `_InactiveRpcError` patterns
5. **Check payment service** — look for `NaN` or `Invalid token` in payment logs
6. **If NOT_FOUND errors** — verify `reloadCatalog` signal handling and `parseCatalog()` mutex usage
7. **If gRPC errors** — verify keepalive parameters are present in `mustConnGRPC()`
8. **If payment errors** — verify amount validation in `charge.js`
