package explore

import "context"

// VisitSavedData enumerates local descriptions before relevance filtering
// and pagination. Avoid live search, implicit pack releases and raw table
// cells. The same store gives both distributions the same inventory.
func VisitSavedData(ctx context.Context, root, catalogID string, visit func(Hit) error) (Page, error) {
	idx, err := (engine{}).local(ctx, root, Filters{CatalogID: catalogID})
	if err != nil {
		return Page{}, err
	}
	for _, r := range idx.rows {
		if err := ctx.Err(); err != nil {
			return Page{}, err
		}
		if err := visit(r.Hit); err != nil {
			return Page{}, err
		}
	}
	return idx.page, nil
}
