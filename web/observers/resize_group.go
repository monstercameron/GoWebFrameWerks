package observers

// ResizeGroupEntry is the new size of one element of a ResizeGroup.
type ResizeGroupEntry struct {
	// ID is the value ResizeGroup.Observe returned for the element.
	ID int
	// Size is the element's content-box size.
	Size SizeEntry
}
