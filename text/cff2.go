package text

import (
	"encoding/binary"
	"fmt"
)

// cff2MaxStack is the operand stack CFF2 asks of an implementation. Values
// wait there with their deltas until blend combines them.
const cff2MaxStack = 513

// parseCFF2 reads a CFF2 table, the outlines of most variable fonts with
// PostScript curves. It has no names, strings, charset or encoding; what
// varies is in the item variation store that the Top DICT points at.
//
// Spec: https://learn.microsoft.com/en-us/typography/opentype/spec/cff2
func parseCFF2(data []byte) (*cffFont, error) {
	fail := func(format string, args ...any) (*cffFont, error) {
		return nil, fmt.Errorf("text: CFF2: "+format, args...)
	}
	if len(data) < 5 {
		return fail("truncated header")
	}
	if data[0] != 2 {
		return fail("unsupported major version %d", data[0])
	}
	hdrSize, topSize := int(data[2]), int(binary.BigEndian.Uint16(data[3:]))
	if hdrSize < 5 || hdrSize+topSize > len(data) {
		return fail("invalid header size %d or Top DICT size %d", hdrSize, topSize)
	}
	top, err := parseCFFDictStack(data[hdrSize:hdrSize+topSize], cff2MaxStack)
	if err != nil {
		return fail("Top DICT: %v", err)
	}
	f := &cffFont{cff2: true}
	if f.globalSubrs, err = parseCFF2Index(data, hdrSize+topSize, "Global Subrs INDEX"); err != nil {
		return fail("%v", err)
	}
	charOff, err := dictOneInt(top, 17, true)
	if err != nil {
		return fail("CharStrings: %v", err)
	}
	if f.charStrings, err = parseCFF2Index(data, charOff, "CharStrings INDEX"); err != nil {
		return fail("%v", err)
	}
	if len(f.charStrings) == 0 {
		return fail("empty CharStrings INDEX")
	}
	if _, varies := top[24]; varies {
		off, err := dictOneInt(top, 24, true)
		if err != nil {
			return fail("vstore: %v", err)
		}
		// The store follows its own 16-bit length.
		if off > len(data)-2 {
			return fail("vstore offset %d outside table", off)
		}
		if f.variations, err = parseItemVariationStore(data[off+2:]); err != nil {
			return fail("vstore: %v", err)
		}
	}
	if err := f.parseCFF2FDs(data, top); err != nil {
		return fail("%v", err)
	}
	return f, nil
}

// parseCFF2FDs reads the Font DICTs. Every CFF2 font has at least one, and
// FDSelect says which one a glyph uses when there are more.
func (f *cffFont) parseCFF2FDs(data []byte, top map[int][]float64) error {
	off, err := dictOneInt(top, 1236, true)
	if err != nil {
		return fmt.Errorf("FDArray: %w", err)
	}
	dicts, err := parseCFF2Index(data, off, "FDArray INDEX")
	if err != nil {
		return err
	}
	if len(dicts) == 0 {
		return fmt.Errorf("empty FDArray INDEX")
	}
	f.fds = make([]cffPrivate, len(dicts))
	for i, raw := range dicts {
		d, err := parseCFFDictStack(raw, cff2MaxStack)
		if err != nil {
			return fmt.Errorf("FDArray DICT %d: %w", i, err)
		}
		if f.fds[i], err = parseCFF2Private(data, d[18]); err != nil {
			return fmt.Errorf("FDArray DICT %d Private: %w", i, err)
		}
	}
	if _, ok := top[1237]; !ok {
		if len(dicts) != 1 {
			return fmt.Errorf("%d Font DICTs without FDSelect", len(dicts))
		}
		f.fdSelect = make([]uint16, len(f.charStrings))
		return nil
	}
	if off, err = dictOneInt(top, 1237, true); err != nil {
		return fmt.Errorf("FDSelect: %w", err)
	}
	if off < len(data) && data[off] == 4 {
		f.fdSelect, err = parseCFF2FDSelect4(data[off+1:], len(f.charStrings), len(dicts))
	} else {
		f.fdSelect, err = parseCFFFDSelect(data, off, len(f.charStrings), len(dicts))
	}
	if err != nil {
		return fmt.Errorf("FDSelect: %w", err)
	}
	return nil
}

// parseCFF2Private reads the Private DICT at the size and offset of at. Its
// hint values may be blends, which are skipped: hints are not executed.
func parseCFF2Private(data []byte, at []float64) (cffPrivate, error) {
	var p cffPrivate
	if len(at) != 2 {
		return p, fmt.Errorf("want a size and an offset, have %d operands", len(at))
	}
	size, sizeErr := cffExactInt(at[0])
	off, offErr := cffExactInt(at[1])
	if sizeErr != nil || offErr != nil || size < 0 || off < 0 || off > len(data) || size > len(data)-off {
		return p, fmt.Errorf("range of %v bytes at %v outside table", at[0], at[1])
	}
	d, err := parseCFFDictStack(data[off:off+size], cff2MaxStack)
	if err != nil {
		return p, err
	}
	if p.vsIndex, err = dictOneInt(d, 22, false); err != nil {
		return p, fmt.Errorf("vsindex: %w", err)
	}
	if _, ok := d[19]; !ok {
		return p, nil
	}
	rel, err := dictOneInt(d, 19, true)
	if err != nil || rel > len(data)-off {
		return p, fmt.Errorf("subrs offset outside table")
	}
	p.localSubrs, err = parseCFF2Index(data, off+rel, "Local Subrs INDEX")
	return p, err
}

func parseCFF2Index(data []byte, pos int, label string) ([][]byte, error) {
	if pos < 0 || pos > len(data)-4 {
		return nil, fmt.Errorf("%s truncated count", label)
	}
	count := binary.BigEndian.Uint32(data[pos:])
	if uint64(count) > uint64(len(data)) {
		return nil, fmt.Errorf("%s truncated offsets", label)
	}
	objects, _, err := parseCFFIndexData(data, pos+4, int(count), label)
	return objects, err
}

// parseCFF2FDSelect4 reads FDSelect format 4, format 3 with wider numbers,
// after its format byte.
func parseCFF2FDSelect4(data []byte, nGlyphs, nFDs int) ([]uint16, error) {
	const rangeSize = 6
	if len(data) < 4 {
		return nil, fmt.Errorf("format 4 truncated range count")
	}
	n := uint64(binary.BigEndian.Uint32(data))
	data = data[4:]
	if n == 0 || len(data) < 4 || n > uint64(len(data)-4)/rangeSize {
		return nil, fmt.Errorf("format 4 truncated ranges")
	}
	out := make([]uint16, nGlyphs)
	first := binary.BigEndian.Uint32(data)
	if first != 0 {
		return nil, fmt.Errorf("first range starts at glyph %d", first)
	}
	for i := range int(n) {
		fd := binary.BigEndian.Uint16(data[4:])
		// The next range's first glyph, or the sentinel after the last one.
		data = data[rangeSize:]
		next := binary.BigEndian.Uint32(data)
		if int(fd) >= nFDs {
			return nil, fmt.Errorf("range %d selects FD %d out of range", i, fd)
		}
		if next <= first || uint64(next) > uint64(nGlyphs) {
			return nil, fmt.Errorf("range %d ends at glyph %d", i, next)
		}
		for g := first; g < next; g++ {
			out[g] = fd
		}
		first = next
	}
	if int(first) != nGlyphs {
		return nil, fmt.Errorf("sentinel %d does not equal glyph count %d", first, nGlyphs)
	}
	return out, nil
}

// decode executes a glyph's charstring at the normalized coordinates, which
// only CFF2 uses; nil is the default instance.
func (f *cffFont) decode(gid uint16, coords []int16) (type2Result, error) {
	charstring, global, private, err := f.glyph(gid)
	if err != nil {
		return type2Result{}, err
	}
	if !f.cff2 {
		return decodeType2(charstring, private.localSubrs, global, private.nominalWidth)
	}
	return runType2(charstring, private.localSubrs, global, 0,
		&type2Blend{store: f.variations, coords: coords, index: private.vsIndex})
}

// type2Blend is the variation state of one running CFF2 charstring.
type type2Blend struct {
	store   *itemVariationStore
	coords  []int16
	index   int       // the variation data in use
	scalars []float64 // how much each of its regions applies; nil until needed
}

// selectData runs vsindex.
func (b *type2Blend) selectData(index int) error {
	if b.store == nil || index < 0 || index >= len(b.store.itemData) {
		return fmt.Errorf("vsindex %d out of range", index)
	}
	b.index, b.scalars = index, nil
	return nil
}

// apply runs blend for n values. The stack ends with the values, then each
// value's deltas, one a region, and is left with the blended values.
func (b *type2Blend) apply(stack []float64, n int) ([]float64, error) {
	if b.scalars == nil {
		if err := b.selectData(b.index); err != nil {
			return stack, err
		}
		regions := b.store.itemData[b.index].regionIndices
		b.scalars = make([]float64, len(regions))
		for i, r := range regions {
			if int(r) >= len(b.store.regions) {
				return stack, fmt.Errorf("blend uses region %d out of range", r)
			}
			b.scalars[i] = float64(b.store.regions[r].computeScalar(b.coords)) / 0x10000
		}
	}
	k := len(b.scalars)
	if n < 0 || n > len(stack) || n*(k+1) > len(stack) {
		return stack, fmt.Errorf("blend of %d values: operand stack underflow", n)
	}
	values := stack[len(stack)-n*(k+1):]
	deltas := values[n:]
	for i := range n {
		for j, s := range b.scalars {
			values[i] += s * deltas[i*k+j]
		}
	}
	return stack[:len(stack)-n*k], nil
}
