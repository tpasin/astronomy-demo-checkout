# PostgreSQL Integration

PostgreSQL has been integrated into the Online Boutique microservices application.

## Database Information

- **Service Name**: `postgresql`
- **Port**: `5432`
- **Database Name**: `boutique`
- **Username**: `boutique_user`
- **Password**: `boutique_password` (stored in secret `postgresql-secret`)

## Connection String

Services can connect to PostgreSQL using:
- **Host**: `postgresql` (Kubernetes service name)
- **Port**: `5432`
- **Database**: `boutique`
- **User**: `boutique_user`
- **Password**: `boutique_password`

**Connection String Format**:
```
postgresql://boutique_user:boutique_password@postgresql:5432/boutique
```

## Database Schema

The following tables have been created:

1. **users** - User management
   - id (UUID)
   - email (VARCHAR)
   - name (VARCHAR)
   - created_at, updated_at (TIMESTAMP)

2. **orders** - Order history
   - id (UUID)
   - user_id (UUID, FK to users)
   - session_id (VARCHAR)
   - order_date (TIMESTAMP)
   - total_amount (DECIMAL)
   - currency (VARCHAR)
   - status (VARCHAR)
   - shipping_address (TEXT)

3. **order_items** - Order line items
   - id (UUID)
   - order_id (UUID, FK to orders)
   - product_id (VARCHAR)
   - quantity (INTEGER)
   - price (DECIMAL)

4. **product_reviews** - Product reviews and ratings
   - id (UUID)
   - product_id (VARCHAR)
   - user_id (UUID, FK to users)
   - rating (INTEGER, 1-5)
   - review_text (TEXT)

5. **cart_backup** - Cart persistence
   - id (UUID)
   - session_id (VARCHAR)
   - product_id (VARCHAR)
   - quantity (INTEGER)

6. **application_events** - Audit trail and events
   - id (UUID)
   - event_type (VARCHAR)
   - session_id (VARCHAR)
   - user_id (UUID, FK to users)
   - event_data (JSONB)

## Using PostgreSQL in Services

### Environment Variables

Add these environment variables to your service deployment:

```yaml
env:
- name: POSTGRES_HOST
  value: "postgresql"
- name: POSTGRES_PORT
  value: "5432"
- name: POSTGRES_DB
  value: "boutique"
- name: POSTGRES_USER
  value: "boutique_user"
- name: POSTGRES_PASSWORD
  valueFrom:
    secretKeyRef:
      name: postgresql-secret
      key: POSTGRES_PASSWORD
```

### Example: Go Service Connection

```go
import (
    "database/sql"
    _ "github.com/lib/pq"
)

func connectPostgreSQL() (*sql.DB, error) {
    connStr := fmt.Sprintf(
        "host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
        os.Getenv("POSTGRES_HOST"),
        os.Getenv("POSTGRES_PORT"),
        os.Getenv("POSTGRES_USER"),
        os.Getenv("POSTGRES_PASSWORD"),
        os.Getenv("POSTGRES_DB"),
    )
    return sql.Open("postgres", connStr)
}
```

### Example: Python Service Connection

```python
import psycopg2
import os

def connect_postgresql():
    return psycopg2.connect(
        host=os.getenv("POSTGRES_HOST", "postgresql"),
        port=os.getenv("POSTGRES_PORT", "5432"),
        database=os.getenv("POSTGRES_DB", "boutique"),
        user=os.getenv("POSTGRES_USER", "boutique_user"),
        password=os.getenv("POSTGRES_PASSWORD", "boutique_password")
    )
```

## Accessing PostgreSQL

### From within Kubernetes cluster

```bash
# Connect to PostgreSQL pod
kubectl exec -it deployment/postgresql -- psql -U boutique_user -d boutique

# Run queries
kubectl exec deployment/postgresql -- psql -U boutique_user -d boutique -c "SELECT * FROM users;"
```

### Port-forward for external access

```bash
kubectl port-forward svc/postgresql 5432:5432
```

Then connect using any PostgreSQL client:
```bash
psql -h localhost -p 5432 -U boutique_user -d boutique
```

## Monitoring

Check PostgreSQL status:
```bash
kubectl get pods -l app=postgresql
kubectl get svc postgresql
kubectl logs -l app=postgresql
```

## Backup and Restore

### Backup
```bash
kubectl exec deployment/postgresql -- pg_dump -U boutique_user boutique > backup.sql
```

### Restore
```bash
kubectl exec -i deployment/postgresql -- psql -U boutique_user boutique < backup.sql
```

## Persistent Storage

PostgreSQL data is stored in a PersistentVolumeClaim (`postgresql-pvc`) with 1Gi storage. The data persists across pod restarts.


