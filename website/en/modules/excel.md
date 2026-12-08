# Excel Import/Export

Provided by the shared `shared/pkg/excel` component (excelize stream writer, bounded memory).

## User Export

Exports filtered users to `.xlsx` while respecting list permissions and data scopes. Uses paged fetching with an explicit 10k-row cap (with clear truncation notice rather than silent loss).

## Bulk User Import

1. Download the sample `.xlsx` template from **Import → Download template**.
2. Fill required and optional columns (username, nickname, initial password, email, mobile, existing department name, status).
3. Upload with **partial-success semantics** — a failing row never aborts the rest; per-row errors (row number, username, reason) are returned and displayed. All create-user validations (tenant quota, duplicates, department bounds) apply.

## Reuse in Your Service

```go
import "github.com/go-admin-kit/services/shared/pkg/excel"

sheet, _ := excel.NewSheet("Orders", []string{"ID", "Customer", "Amount"}, []float64{8, 24, 12})
for _, o := range orders {
    _ = sheet.AppendRow(o.ID, o.Customer, float64(o.AmountCents)/100)
}
_ = sheet.WriteHTTP(c.Writer, "orders.xlsx")
```

Parsing uses `excel.ReadFirstSheet(reader, maxRows)` (errors on overflow instead of silent truncation). The frontend ships a generic `ExcelImportModal` (template download, drag-drop upload, and per-row error table).
