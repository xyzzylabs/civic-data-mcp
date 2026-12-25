package portalcatalog

// ReadIndex opens the same content-checked index as Search. Cross-source
// discovery can evaluate all titles and fields in one bounded read.
func ReadIndex(store, id string) (Index, error) {
	return load(store, id)
}
