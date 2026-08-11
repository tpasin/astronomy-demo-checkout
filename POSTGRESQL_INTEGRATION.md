# PostgreSQL Integration Summary

PostgreSQL has been integrated into **2 services**:

## 1. Checkout Service (Go)

### Changes Made:
- **File**: `src/checkoutservice/main.go`
  - Added PostgreSQL driver import (`github.com/lib/pq`)
  - Added `db *sql.DB` field to `checkoutService` struct
  - Added `initPostgreSQL()` function to establish database connection
  - Added `saveOrderToPostgreSQL()` function to persist orders
  - Modified `PlaceOrder()` to save orders to PostgreSQL after successful checkout

- **File**: `src/checkoutservice/go.mod`
  - Added dependency: `github.com/lib/pq v1.10.9`

- **File**: `kubernetes-manifests/checkoutservice.yaml`
  - Added PostgreSQL environment variables:
    - `POSTGRES_HOST`: postgresql
    - `POSTGRES_PORT`: 5432
    - `POSTGRES_DB`: boutique
    - `POSTGRES_USER`: boutique_user
    - `POSTGRES_PASSWORD`: From secret `postgresql-secret`

### Functionality:
- **Order Persistence**: When an order is placed, it's automatically saved to PostgreSQL
- **Order Items**: All order items are stored in the `order_items` table
- **Event Logging**: Order placement events are logged to `application_events` table
- **Graceful Degradation**: If PostgreSQL is unavailable, checkout still works (logs warning)

### Database Tables Used:
- `orders` - Main order information
- `order_items` - Order line items
- `application_events` - Order placement events

## 2. Cart Service (C#)

### Changes Made:
- **File**: `src/cartservice/src/cartstore/PostgreSQLCartBackup.cs` (NEW)
  - Created new PostgreSQL backup service
  - Implements cart backup functionality
  - Non-blocking backup operations

- **File**: `src/cartservice/src/cartstore/RedisCartStore.cs`
  - Integrated PostgreSQL backup into RedisCartStore
  - Cart operations now backup to PostgreSQL asynchronously
  - Added backup on `AddItemAsync()` and cleanup on `EmptyCartAsync()`

- **File**: `src/cartservice/src/Startup.cs`
  - Registered `PostgreSQLCartBackup` service
  - Updated `RedisCartStore` initialization to include backup service

- **File**: `kubernetes-manifests/cartservice.yaml`
  - Added PostgreSQL environment variables (same as checkout service)

### Functionality:
- **Cart Backup**: Cart data is backed up to PostgreSQL `cart_backup` table
- **Non-Blocking**: Backup operations run asynchronously, don't affect cart performance
- **Redis Primary**: Redis remains the primary cart storage (fast, in-memory)
- **PostgreSQL Secondary**: PostgreSQL provides persistence and backup

### Database Tables Used:
- `cart_backup` - Cart persistence/backup

## Next Steps

### To Deploy Updated Services:

1. **Rebuild Docker Images**:
   ```bash
   # For checkout service
   cd src/checkoutservice
   docker build -t checkoutservice:latest .
   kind load docker-image checkoutservice:latest --name hagia
   
   # For cart service
   cd src/cartservice/src
   docker build -t cartservice:latest .
   kind load docker-image cartservice:latest --name hagia
   ```

2. **Restart Deployments**:
   ```bash
   kubectl rollout restart deployment/checkoutservice deployment/cartservice
   kubectl rollout status deployment/checkoutservice deployment/cartservice
   ```

3. **Verify Integration**:
   ```bash
   # Check PostgreSQL for orders
   kubectl exec deployment/postgresql -- psql -U boutique_user -d boutique -c "SELECT * FROM orders LIMIT 5;"
   
   # Check PostgreSQL for cart backups
   kubectl exec deployment/postgresql -- psql -U boutique_user -d boutique -c "SELECT * FROM cart_backup LIMIT 5;"
   
   # Check service logs
   kubectl logs -l app=checkoutservice --tail=20 | grep -i postgres
   kubectl logs -l app=cartservice --tail=20 | grep -i postgres
   ```

## Testing

### Test Order Storage:
1. Place an order through the frontend
2. Check PostgreSQL:
   ```sql
   SELECT o.id, o.session_id, o.total_amount, o.currency, o.status, 
          COUNT(oi.id) as item_count
   FROM orders o
   LEFT JOIN order_items oi ON o.id = oi.order_id
   GROUP BY o.id
   ORDER BY o.order_date DESC
   LIMIT 10;
   ```

### Test Cart Backup:
1. Add items to cart
2. Check PostgreSQL:
   ```sql
   SELECT session_id, product_id, quantity, updated_at
   FROM cart_backup
   ORDER BY updated_at DESC
   LIMIT 10;
   ```

## Connection Details

Both services connect to PostgreSQL using:
- **Host**: `postgresql` (Kubernetes service name)
- **Port**: `5432`
- **Database**: `boutique`
- **User**: `boutique_user`
- **Password**: From Kubernetes secret `postgresql-secret`

## Notes

- PostgreSQL connection is optional - services will continue to work if PostgreSQL is unavailable
- Cart service uses Redis as primary storage, PostgreSQL as backup
- Checkout service saves orders to PostgreSQL after successful payment
- All database operations include error handling and logging


