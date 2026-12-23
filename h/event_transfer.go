package h

import "slices"

// DropEffect is what the pointer shows while something is dragged over a place
// that may take it. See Event.SetDropEffect.
type DropEffect string

const (
	// DropNone shows that the place does not take what is dragged.
	DropNone DropEffect = "none"
	// DropCopy shows that a copy is made.
	DropCopy DropEffect = "copy"
	// DropLink shows that a link is made.
	DropLink DropEffect = "link"
	// DropMove shows that what is dragged is moved.
	DropMove DropEffect = "move"
)

// filesDataType is the entry of dataTransfer.types that stands for files.
const filesDataType = "Files"

// DataTypes returns the types of what a drag, drop, copy, cut or paste event
// carries: "Files" for files, and formats such as "text/plain" or
// "text/uri-list" for the rest. It returns nil for other events.
//
// During dragenter and dragover a browser keeps the content back, so Files,
// FilesCount and DataText are empty until the drop. The types are known all
// along, which lets a page say beforehand what letting go will do. In the
// browser they are read when called; natively DataTypes returns what a test
// harness such as testkit set.
func (e Event) DataTypes() []string { return eventDataTypes(e) }

// HasFiles reports whether the drag, drop or paste event carries files. Unlike
// FilesCount it is right before the drop too; see DataTypes.
func (e Event) HasFiles() bool { return slices.Contains(e.DataTypes(), filesDataType) }

// SetDropEffect sets what the pointer shows while something is dragged over the
// element. Call it in a dragenter or dragover handler, together with
// PreventDefault: without that the browser takes the place for one where
// nothing can be dropped and shows DropNone. A browser also shows DropNone for
// an effect that the source of the drag does not allow. It does nothing for
// events other than drag events.
func (e Event) SetDropEffect(effect DropEffect) {
	switch effect {
	case DropNone, DropCopy, DropLink, DropMove:
		setEventDropEffect(e, effect)
	}
}
