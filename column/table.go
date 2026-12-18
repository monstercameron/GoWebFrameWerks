package column

import (
	"context"
	"math"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type colOps interface {
	colName() string
	grow(n int)
	reserve(n int)
	swapRemove(row, last int)
	clear()
}

// Table stores tabular rows in Struct-of-Arrays (columnar) layout using flat,
// pointer-free slices so large datasets (100k-1M+ rows) incur zero per-row
// GC pointer scanning.
type Table struct {
	rows         int
	capHint      int
	cols         []colOps
	colIndex     map[string]int
	pool         *StringPool
	lenSig       *rx.Signal[int]
	contentSig   *rx.Signal[uint64]
	contentVer   uint64
	batchDepth   int
	dirtyLen     bool
	dirtyContent bool
}

// NewTable creates an empty columnar Table with an optional initial row
// capacity hint applied to columns as they are added.
func NewTable(capHint int) *Table {
	if capHint < 0 {
		capHint = 0
	}
	return &Table{
		capHint:    capHint,
		colIndex:   make(map[string]int),
		pool:       NewStringPool(),
		lenSig:     rx.New[int](0),
		contentSig: rx.New[uint64](0),
	}
}

func (t *Table) initialCap() int {
	if t.capHint > t.rows {
		return t.capHint
	}
	return t.rows
}

func (t *Table) registerCol(c colOps) {
	t.colIndex[c.colName()] = len(t.cols)
	t.cols = append(t.cols, c)
}

func (t *Table) lookupCol(name string) (colOps, bool) {
	if t == nil || t.colIndex == nil {
		return nil, false
	}
	idx, ok := t.colIndex[name]
	if !ok || idx < 0 || idx >= len(t.cols) {
		return nil, false
	}
	return t.cols[idx], true
}

func (t *Table) markDirty(lenChanged, contentChanged bool) {
	if lenChanged {
		t.dirtyLen = true
	}
	if contentChanged {
		t.dirtyContent = true
	}
	if t.batchDepth == 0 {
		t.Commit()
	}
}

// Pool returns the Table's shared StringPool used by DictCol columns.
func (t *Table) Pool() *StringPool {
	if t == nil {
		return nil
	}
	return t.pool
}

// AddIntCol adds an int64 column named name to t.
// If a column with the same name already exists as *IntCol, it is returned.
// If a column with the same name exists with a different type, nil is returned.
func (t *Table) AddIntCol(name string) *IntCol {
	if t == nil {
		return nil
	}
	if existing, ok := t.lookupCol(name); ok {
		c, _ := existing.(*IntCol)
		return c
	}
	c := &IntCol{
		name:  name,
		table: t,
		data:  make([]int64, t.rows, t.initialCap()),
	}
	t.registerCol(c)
	return c
}

// AddFloatCol adds a float64 column named name to t.
// If a column with the same name already exists as *FloatCol, it is returned.
// If a column with the same name exists with a different type, nil is returned.
func (t *Table) AddFloatCol(name string) *FloatCol {
	if t == nil {
		return nil
	}
	if existing, ok := t.lookupCol(name); ok {
		c, _ := existing.(*FloatCol)
		return c
	}
	c := &FloatCol{
		name:  name,
		table: t,
		data:  make([]float64, t.rows, t.initialCap()),
	}
	t.registerCol(c)
	return c
}

// AddBoolCol adds a bit-packed bool column named name to t (1 bit per row).
// If a column with the same name already exists as *BoolCol, it is returned.
// If a column with the same name exists with a different type, nil is returned.
func (t *Table) AddBoolCol(name string) *BoolCol {
	if t == nil {
		return nil
	}
	if existing, ok := t.lookupCol(name); ok {
		c, _ := existing.(*BoolCol)
		return c
	}
	words := (t.rows + 63) >> 6
	capWords := (t.initialCap() + 63) >> 6
	c := &BoolCol{
		name:   name,
		table:  t,
		data:   make([]uint64, words, capWords),
		length: t.rows,
	}
	t.registerCol(c)
	return c
}

// AddDictCol adds a dictionary-encoded string column named name backed by t's
// shared StringPool and stored as flat []uint32 IDs.
// If a column with the same name already exists as *DictCol, it is returned.
// If a column with the same name exists with a different type, nil is returned.
func (t *Table) AddDictCol(name string) *DictCol {
	if t == nil {
		return nil
	}
	if existing, ok := t.lookupCol(name); ok {
		c, _ := existing.(*DictCol)
		return c
	}
	c := &DictCol{
		name:  name,
		table: t,
		pool:  t.pool,
		data:  make([]uint32, t.rows, t.initialCap()),
	}
	t.registerCol(c)
	return c
}

// AppendRow appends a single zero-initialized row across all columns and
// returns its row index. Returns -1 if t is nil.
func (t *Table) AppendRow() int {
	if t == nil {
		return -1
	}
	row := t.rows
	t.rows++
	for _, c := range t.cols {
		c.grow(1)
	}
	t.markDirty(true, true)
	return row
}

// Grow appends n zero-initialized rows across all columns.
func (t *Table) Grow(n int) {
	if t == nil || n <= 0 {
		return
	}
	t.rows += n
	for _, c := range t.cols {
		c.grow(n)
	}
	t.markDirty(true, true)
}

// Reserve ensures every existing and future column has capacity for at least n
// total rows without changing the table length.
func (t *Table) Reserve(n int) {
	if t == nil || n <= 0 {
		return
	}
	if n > t.capHint {
		t.capHint = n
	}
	for _, c := range t.cols {
		c.reserve(n)
	}
}

// SwapRemove deletes row in O(1) time by moving the last row into row's slot.
// Row order is not preserved. Out-of-bounds indices are ignored.
func (t *Table) SwapRemove(row int) {
	if t == nil || row < 0 || row >= t.rows {
		return
	}
	last := t.rows - 1
	for _, c := range t.cols {
		c.swapRemove(row, last)
	}
	t.rows = last
	t.markDirty(true, true)
}

// Clear removes all rows across all columns and resets the shared StringPool,
// retaining allocated backing capacity for reuse.
func (t *Table) Clear() {
	if t == nil {
		return
	}
	hadRows := t.rows > 0
	t.rows = 0
	for _, c := range t.cols {
		c.clear()
	}
	if t.pool != nil {
		t.pool.Clear()
	}
	if hadRows {
		t.markDirty(true, true)
	}
}

// Len returns the current row count and subscribes tr to length changes.
func (t *Table) Len(tr *rx.Track) int {
	if t == nil {
		return 0
	}
	return t.lenSig.Get(tr)
}

// PeekLen returns the current row count without tracking dependencies.
func (t *Table) PeekLen() int {
	if t == nil {
		return 0
	}
	return t.rows
}

// ContentVersion returns the monotonically increasing table content version
// and subscribes tr without copying row data.
func (t *Table) ContentVersion(tr *rx.Track) uint64 {
	if t == nil {
		return 0
	}
	return t.contentSig.Get(tr)
}

// Commit publishes any pending length or content changes to reactive
// subscribers, bumping ContentVersion at most once per Commit call.
func (t *Table) Commit() {
	if t == nil {
		return
	}
	lenChanged := t.dirtyLen
	contentChanged := t.dirtyContent
	t.dirtyLen = false
	t.dirtyContent = false
	if lenChanged {
		t.lenSig.Set(t.rows)
	}
	if contentChanged {
		t.contentVer++
		t.contentSig.Set(t.contentVer)
	}
}

// Batch runs fn while coalescing structural and cell mutations so that Len and
// ContentVersion update at most once when the outermost Batch exits.
func (t *Table) Batch(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	if t == nil {
		fn()
		return
	}
	t.batchDepth++
	rx.Batch(ctx, func() {
		defer func() {
			t.batchDepth--
			if t.batchDepth == 0 {
				t.Commit()
			}
		}()
		fn()
	})
}

// IntCol is a flat, pointer-free []int64 column.
type IntCol struct {
	name  string
	table *Table
	data  []int64
}

// Name returns the column name.
func (c *IntCol) Name() string {
	if c == nil {
		return ""
	}
	return c.name
}

// Len returns the number of rows in the column.
func (c *IntCol) Len() int {
	if c == nil {
		return 0
	}
	return len(c.data)
}

// Get returns the value at row, or 0 if c is nil or row is out of bounds.
func (c *IntCol) Get(row int) int64 {
	if c == nil || row < 0 || row >= len(c.data) {
		return 0
	}
	return c.data[row]
}

// Set updates row to v. No-op if c is nil or row is out of bounds.
func (c *IntCol) Set(row int, v int64) {
	if c == nil || row < 0 || row >= len(c.data) {
		return
	}
	if c.data[row] == v {
		return
	}
	c.data[row] = v
	if c.table != nil {
		c.table.markDirty(false, true)
	}
}

func (c *IntCol) colName() string { return c.name }

func (c *IntCol) grow(n int) {
	total := len(c.data) + n
	if total <= cap(c.data) {
		c.data = c.data[:total]
		return
	}
	newCap := cap(c.data) * 2
	if newCap < total {
		newCap = total
	}
	next := make([]int64, total, newCap)
	copy(next, c.data)
	c.data = next
}

func (c *IntCol) reserve(n int) {
	if n <= cap(c.data) {
		return
	}
	next := make([]int64, len(c.data), n)
	copy(next, c.data)
	c.data = next
}

func (c *IntCol) swapRemove(row, last int) {
	if row != last {
		c.data[row] = c.data[last]
	}
	c.data[last] = 0
	c.data = c.data[:last]
}

func (c *IntCol) clear() {
	clear(c.data)
	c.data = c.data[:0]
}

// FloatCol is a flat, pointer-free []float64 column.
type FloatCol struct {
	name  string
	table *Table
	data  []float64
}

// Name returns the column name.
func (c *FloatCol) Name() string {
	if c == nil {
		return ""
	}
	return c.name
}

// Len returns the number of rows in the column.
func (c *FloatCol) Len() int {
	if c == nil {
		return 0
	}
	return len(c.data)
}

// Get returns the value at row, or 0 if c is nil or row is out of bounds.
func (c *FloatCol) Get(row int) float64 {
	if c == nil || row < 0 || row >= len(c.data) {
		return 0
	}
	return c.data[row]
}

// Set updates row to v. No-op if c is nil or row is out of bounds.
func (c *FloatCol) Set(row int, v float64) {
	if c == nil || row < 0 || row >= len(c.data) {
		return
	}
	if math.Float64bits(c.data[row]) == math.Float64bits(v) {
		return
	}
	c.data[row] = v
	if c.table != nil {
		c.table.markDirty(false, true)
	}
}

func (c *FloatCol) colName() string { return c.name }

func (c *FloatCol) grow(n int) {
	total := len(c.data) + n
	if total <= cap(c.data) {
		c.data = c.data[:total]
		return
	}
	newCap := cap(c.data) * 2
	if newCap < total {
		newCap = total
	}
	next := make([]float64, total, newCap)
	copy(next, c.data)
	c.data = next
}

func (c *FloatCol) reserve(n int) {
	if n <= cap(c.data) {
		return
	}
	next := make([]float64, len(c.data), n)
	copy(next, c.data)
	c.data = next
}

func (c *FloatCol) swapRemove(row, last int) {
	if row != last {
		c.data[row] = c.data[last]
	}
	c.data[last] = 0
	c.data = c.data[:last]
}

func (c *FloatCol) clear() {
	clear(c.data)
	c.data = c.data[:0]
}

// BoolCol is a bit-packed, pointer-free boolean column (1 bit per row).
type BoolCol struct {
	name   string
	table  *Table
	data   []uint64
	length int
}

// Name returns the column name.
func (c *BoolCol) Name() string {
	if c == nil {
		return ""
	}
	return c.name
}

// Len returns the number of rows in the column.
func (c *BoolCol) Len() int {
	if c == nil {
		return 0
	}
	return c.length
}

// Get returns the value at row, or false if c is nil or row is out of bounds.
func (c *BoolCol) Get(row int) bool {
	if c == nil || row < 0 || row >= c.length {
		return false
	}
	return (c.data[row>>6] & (uint64(1) << (uint(row) & 63))) != 0
}

// Set updates row to v. No-op if c is nil or row is out of bounds.
func (c *BoolCol) Set(row int, v bool) {
	if c == nil || row < 0 || row >= c.length {
		return
	}
	idx := row >> 6
	mask := uint64(1) << (uint(row) & 63)
	old := c.data[idx]
	var next uint64
	if v {
		next = old | mask
	} else {
		next = old &^ mask
	}
	if next == old {
		return
	}
	c.data[idx] = next
	if c.table != nil {
		c.table.markDirty(false, true)
	}
}

func (c *BoolCol) colName() string { return c.name }

func (c *BoolCol) grow(n int) {
	c.length += n
	needWords := (c.length + 63) >> 6
	if needWords <= len(c.data) {
		return
	}
	if needWords <= cap(c.data) {
		c.data = c.data[:needWords]
		return
	}
	newCap := cap(c.data) * 2
	if newCap < needWords {
		newCap = needWords
	}
	next := make([]uint64, needWords, newCap)
	copy(next, c.data)
	c.data = next
}

func (c *BoolCol) reserve(n int) {
	needWords := (n + 63) >> 6
	if needWords <= cap(c.data) {
		return
	}
	next := make([]uint64, len(c.data), needWords)
	copy(next, c.data)
	c.data = next
}

func (c *BoolCol) swapRemove(row, last int) {
	if row != last {
		lastBit := (c.data[last>>6] & (uint64(1) << (uint(last) & 63))) != 0
		rowIdx := row >> 6
		rowMask := uint64(1) << (uint(row) & 63)
		if lastBit {
			c.data[rowIdx] |= rowMask
		} else {
			c.data[rowIdx] &^= rowMask
		}
	}
	c.data[last>>6] &^= uint64(1) << (uint(last) & 63)
	c.length = last
	needWords := (c.length + 63) >> 6
	if needWords < len(c.data) {
		c.data = c.data[:needWords]
	}
}

func (c *BoolCol) clear() {
	clear(c.data)
	c.data = c.data[:0]
	c.length = 0
}

// DictCol is a pointer-free []uint32 column of interned string IDs backed by a
// StringPool.
type DictCol struct {
	name  string
	table *Table
	pool  *StringPool
	data  []uint32
}

// Name returns the column name.
func (c *DictCol) Name() string {
	if c == nil {
		return ""
	}
	return c.name
}

// Len returns the number of rows in the column.
func (c *DictCol) Len() int {
	if c == nil {
		return 0
	}
	return len(c.data)
}

// Pool returns the StringPool backing this column.
func (c *DictCol) Pool() *StringPool {
	if c == nil {
		return nil
	}
	return c.pool
}

// GetID returns the interned string ID at row, or 0 if c is nil or row is out
// of bounds.
func (c *DictCol) GetID(row int) uint32 {
	if c == nil || row < 0 || row >= len(c.data) {
		return 0
	}
	return c.data[row]
}

// SetID sets the interned string ID at row. No-op if c is nil, row is out of
// bounds, or id is not present in the column's StringPool.
func (c *DictCol) SetID(row int, id uint32) {
	if c == nil || row < 0 || row >= len(c.data) {
		return
	}
	if id != 0 && (c.pool == nil || int(id) >= c.pool.Len()) {
		return
	}
	if c.data[row] == id {
		return
	}
	c.data[row] = id
	if c.table != nil {
		c.table.markDirty(false, true)
	}
}

// GetString resolves and returns the string at row, or "" if c is nil or row
// is out of bounds.
func (c *DictCol) GetString(row int) string {
	if c == nil || row < 0 || row >= len(c.data) {
		return ""
	}
	return c.pool.String(c.data[row])
}

// SetString interns s in the backing StringPool and stores its uint32 ID at
// row. No-op if c is nil or row is out of bounds.
func (c *DictCol) SetString(row int, s string) {
	if c == nil || row < 0 || row >= len(c.data) {
		return
	}
	var id uint32
	if s != "" && c.pool != nil {
		id = c.pool.Intern(s)
	}
	if c.data[row] == id {
		return
	}
	c.data[row] = id
	if c.table != nil {
		c.table.markDirty(false, true)
	}
}

func (c *DictCol) colName() string { return c.name }

func (c *DictCol) grow(n int) {
	total := len(c.data) + n
	if total <= cap(c.data) {
		c.data = c.data[:total]
		return
	}
	newCap := cap(c.data) * 2
	if newCap < total {
		newCap = total
	}
	next := make([]uint32, total, newCap)
	copy(next, c.data)
	c.data = next
}

func (c *DictCol) reserve(n int) {
	if n <= cap(c.data) {
		return
	}
	next := make([]uint32, len(c.data), n)
	copy(next, c.data)
	c.data = next
}

func (c *DictCol) swapRemove(row, last int) {
	if row != last {
		c.data[row] = c.data[last]
	}
	c.data[last] = 0
	c.data = c.data[:last]
}

func (c *DictCol) clear() {
	clear(c.data)
	c.data = c.data[:0]
}
