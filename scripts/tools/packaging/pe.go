package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/png"
	"os"
	"sort"
)

type peImage struct {
	data     []byte
	sections []peSection
}

type peSection struct {
	virtualAddress uint32
	virtualSize    uint32
	rawSize        uint32
	rawOffset      uint32
}

type resEntry struct {
	id     uint32
	named  bool
	subdir bool
	offset uint32
}

type pngIcon struct {
	width  int
	height int
	size   int
}

type resourceMap map[uint32]map[uint32]map[uint32][]byte

func verifyPE(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	img, resOff, resSize, err := parsePEResources(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if resOff == 0 || resSize == 0 {
		return fmt.Errorf("%s: missing PE resource directory", path)
	}
	resBase := int(resOff)
	if resBase+int(resSize) > len(img.data) {
		return fmt.Errorf("%s: resource directory exceeds file size", path)
	}
	res := img.data[resBase : resBase+int(resSize)]
	tree, err := readResourceTree(img, res)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := verifyResources(tree); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func readResourceTree(img *peImage, res []byte) (resourceMap, error) {
	root, err := readResourceDir(res, 0)
	if err != nil {
		return nil, err
	}
	tree := resourceMap{}
	for _, typeEntry := range root {
		if typeEntry.named || !typeEntry.subdir {
			continue
		}
		typeDir, err := readResourceDir(res, int(typeEntry.offset))
		if err != nil {
			return nil, err
		}
		for _, idEntry := range typeDir {
			if idEntry.named || !idEntry.subdir {
				continue
			}
			idDir, err := readResourceDir(res, int(idEntry.offset))
			if err != nil {
				return nil, err
			}
			for _, langEntry := range idDir {
				if langEntry.subdir {
					continue
				}
				data, err := img.resourceData(res, int(langEntry.offset))
				if err != nil {
					return nil, err
				}
				byType := tree[typeEntry.id]
				if byType == nil {
					byType = map[uint32]map[uint32][]byte{}
					tree[typeEntry.id] = byType
				}
				byID := byType[idEntry.id]
				if byID == nil {
					byID = map[uint32][]byte{}
					byType[idEntry.id] = byID
				}
				byID[langEntry.id] = data
			}
		}
	}
	return tree, nil
}

func verifyResources(tree resourceMap) error {
	if err := verifyIconResources(tree); err != nil {
		return err
	}
	if err := verifyVersionResource(tree); err != nil {
		return err
	}
	if err := verifyManifestResource(tree); err != nil {
		return err
	}
	return nil
}

func verifyIconResources(tree resourceMap) error {
	iconIDs := sortedUint32Keys(tree[rtIcon])
	if len(iconIDs) == 0 {
		return fmt.Errorf("missing RT_ICON resource")
	}
	icons := make(map[uint16]pngIcon, len(iconIDs))
	for _, rawID := range iconIDs {
		if rawID > 0xffff {
			return fmt.Errorf("RT_ICON id %d exceeds 16 bits", rawID)
		}
		langs := tree[rtIcon][rawID]
		for _, lang := range sortedUint32Keys(langs) {
			data := langs[lang]
			meta, err := inspectIconPNG(data)
			if err != nil {
				return fmt.Errorf("RT_ICON id %d: %w", rawID, err)
			}
			if existing, ok := icons[uint16(rawID)]; ok && existing != meta {
				return fmt.Errorf("RT_ICON id %d has inconsistent image sizes", rawID)
			}
			icons[uint16(rawID)] = meta
		}
	}
	groupIDs := sortedUint32Keys(tree[rtGroupIcon])
	if len(groupIDs) == 0 {
		return fmt.Errorf("missing RT_GROUP_ICON resource")
	}
	covered := map[int]bool{}
	groups := 0
	for _, groupID := range groupIDs {
		langs := tree[rtGroupIcon][groupID]
		for _, lang := range sortedUint32Keys(langs) {
			local, err := validateGroupIcon(langs[lang], icons)
			if err != nil {
				return fmt.Errorf("RT_GROUP_ICON id %d: %w", groupID, err)
			}
			groups++
			for size := range local {
				covered[size] = true
			}
		}
	}
	if groups == 0 {
		return fmt.Errorf("RT_GROUP_ICON resource has no icon group data")
	}
	missing := make([]int, 0)
	for _, size := range requiredIconSizes {
		if !covered[size] {
			missing = append(missing, size)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("RT_GROUP_ICON is missing required icon sizes: %v", missing)
	}
	return nil
}

func inspectIconPNG(data []byte) (pngIcon, error) {
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return pngIcon{}, fmt.Errorf("icon payload is not a PNG")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return pngIcon{}, fmt.Errorf("decode PNG header: %w", err)
	}
	if cfg.Width <= 0 || cfg.Width != cfg.Height {
		return pngIcon{}, fmt.Errorf("icon must be square, got %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Width > maxWindowsIconSize {
		return pngIcon{}, fmt.Errorf("icon size %d exceeds %d", cfg.Width, maxWindowsIconSize)
	}
	return pngIcon{width: cfg.Width, height: cfg.Height, size: len(data)}, nil
}

func verifyVersionResource(tree resourceMap) error {
	found := false
	for _, langs := range tree[rtVersion] {
		for _, data := range langs {
			found = true
			if len(data) < 40 || !bytes.Contains(data, []byte{0xbd, 0x04, 0xef, 0xfe}) {
				return fmt.Errorf("RT_VERSION resource is missing VS_VERSION_INFO fixed data")
			}
		}
	}
	if !found {
		return fmt.Errorf("missing RT_VERSION resource")
	}
	return nil
}

func verifyManifestResource(tree resourceMap) error {
	found := false
	for _, langs := range tree[rtManifest] {
		for _, data := range langs {
			found = true
			if err := validateManifestXML(data); err != nil {
				return fmt.Errorf("RT_MANIFEST resource is invalid: %w", err)
			}
		}
	}
	if !found {
		return fmt.Errorf("missing RT_MANIFEST resource")
	}
	return nil
}

func validateGroupIcon(data []byte, icons map[uint16]pngIcon) (map[int]bool, error) {
	if len(data) < 6 {
		return nil, fmt.Errorf("group icon data is truncated")
	}
	reserved := binary.LittleEndian.Uint16(data[0:])
	kind := binary.LittleEndian.Uint16(data[2:])
	count := int(binary.LittleEndian.Uint16(data[4:]))
	if reserved != 0 || kind != 1 || count == 0 {
		return nil, fmt.Errorf("group icon header is invalid")
	}
	if len(data) < 6+14*count {
		return nil, fmt.Errorf("group icon entries are truncated")
	}
	covered := map[int]bool{}
	seenIDs := map[uint16]bool{}
	for i := range count {
		entry := data[6+14*i:]
		width := int(entry[0])
		height := int(entry[1])
		if width == 0 {
			width = 256
		}
		if height == 0 {
			height = 256
		}
		id := binary.LittleEndian.Uint16(entry[12:])
		if seenIDs[id] {
			return nil, fmt.Errorf("group icon references RT_ICON id %d more than once", id)
		}
		seenIDs[id] = true
		meta, ok := icons[id]
		if !ok {
			return nil, fmt.Errorf("group icon references missing RT_ICON id %d", id)
		}
		if meta.width != width || meta.height != height {
			return nil, fmt.Errorf("group icon entry %dx%d does not match RT_ICON id %d payload %dx%d", width, height, id, meta.width, meta.height)
		}
		if declared := binary.LittleEndian.Uint32(entry[8:]); int(declared) != meta.size {
			return nil, fmt.Errorf("group icon entry for RT_ICON id %d declares %d bytes, payload is %d", id, declared, meta.size)
		}
		covered[width] = true
	}
	return covered, nil
}

func parsePEResources(data []byte) (*peImage, uint32, uint32, error) {
	if len(data) < 0x40 || data[0] != 'M' || data[1] != 'Z' {
		return nil, 0, 0, fmt.Errorf("not a PE executable")
	}
	peOff := int(binary.LittleEndian.Uint32(data[0x3c:]))
	if peOff < 0 || peOff+24 > len(data) {
		return nil, 0, 0, fmt.Errorf("invalid PE header offset")
	}
	if string(data[peOff:peOff+4]) != "PE\x00\x00" {
		return nil, 0, 0, fmt.Errorf("missing PE signature")
	}
	numSections := int(binary.LittleEndian.Uint16(data[peOff+6:]))
	optSize := int(binary.LittleEndian.Uint16(data[peOff+20:]))
	opt := peOff + 24
	if optSize < 2 || opt+optSize > len(data) {
		return nil, 0, 0, fmt.Errorf("invalid optional header")
	}
	var ddOff, numRvaOff int
	switch binary.LittleEndian.Uint16(data[opt:]) {
	case 0x10b:
		ddOff, numRvaOff = opt+96, opt+92
	case 0x20b:
		ddOff, numRvaOff = opt+112, opt+108
	default:
		return nil, 0, 0, fmt.Errorf("unsupported optional header magic")
	}
	if ddOff+24 > opt+optSize || numRvaOff+4 > opt+optSize {
		return nil, 0, 0, fmt.Errorf("optional header is too small for data directories")
	}
	numRva := binary.LittleEndian.Uint32(data[numRvaOff:])
	if numRva <= 2 {
		return nil, 0, 0, fmt.Errorf("missing resource data directory")
	}
	resRVA := binary.LittleEndian.Uint32(data[ddOff+16:])
	resSize := binary.LittleEndian.Uint32(data[ddOff+20:])

	secTable := opt + optSize
	if secTable+numSections*40 > len(data) {
		return nil, 0, 0, fmt.Errorf("invalid section table")
	}
	img := &peImage{data: data}
	for i := range numSections {
		sh := secTable + i*40
		sec := peSection{
			virtualSize:    binary.LittleEndian.Uint32(data[sh+8:]),
			virtualAddress: binary.LittleEndian.Uint32(data[sh+12:]),
			rawSize:        binary.LittleEndian.Uint32(data[sh+16:]),
			rawOffset:      binary.LittleEndian.Uint32(data[sh+20:]),
		}
		img.sections = append(img.sections, sec)
	}
	if resRVA == 0 || resSize == 0 {
		return img, 0, 0, nil
	}
	resOff, err := img.rvaToOffset(resRVA)
	if err != nil {
		return nil, 0, 0, err
	}
	return img, resOff, resSize, nil
}

func (img *peImage) rvaToOffset(rva uint32) (uint32, error) {
	for _, sec := range img.sections {
		span := uint64(max(sec.virtualSize, sec.rawSize))
		start := uint64(sec.virtualAddress)
		if uint64(rva) >= start && uint64(rva) < start+span {
			delta := uint64(rva) - start
			if delta >= uint64(sec.rawSize) {
				return 0, fmt.Errorf("RVA 0x%x is outside section raw data", rva)
			}
			offset := uint64(sec.rawOffset) + delta
			if offset >= uint64(len(img.data)) {
				return 0, fmt.Errorf("RVA 0x%x maps past end of file", rva)
			}
			return uint32(offset), nil
		}
	}
	return 0, fmt.Errorf("RVA 0x%x is not mapped by any section", rva)
}

func readResourceDir(buf []byte, off int) ([]resEntry, error) {
	if off < 0 || off+16 > len(buf) {
		return nil, fmt.Errorf("resource directory offset out of range")
	}
	named := int(binary.LittleEndian.Uint16(buf[off+12:]))
	ids := int(binary.LittleEndian.Uint16(buf[off+14:]))
	total := named + ids
	if off+16+8*total > len(buf) {
		return nil, fmt.Errorf("resource directory entries out of range")
	}
	entries := make([]resEntry, 0, total)
	for i := range total {
		pos := off + 16 + 8*i
		name := binary.LittleEndian.Uint32(buf[pos:])
		ptr := binary.LittleEndian.Uint32(buf[pos+4:])
		entry := resEntry{
			subdir: ptr&0x80000000 != 0,
			offset: ptr & 0x7fffffff,
		}
		if name&0x80000000 != 0 {
			entry.named = true
			entry.id = name & 0x7fffffff
		} else {
			entry.id = name
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (img *peImage) resourceData(res []byte, entryOff int) ([]byte, error) {
	if entryOff < 0 || entryOff+16 > len(res) {
		return nil, fmt.Errorf("resource data entry out of range")
	}
	rva := binary.LittleEndian.Uint32(res[entryOff:])
	size := binary.LittleEndian.Uint32(res[entryOff+4:])
	if size == 0 {
		return nil, fmt.Errorf("resource data entry is empty")
	}
	offset, err := img.rvaToOffset(rva)
	if err != nil {
		return nil, err
	}
	if uint64(offset)+uint64(size) > uint64(len(img.data)) {
		return nil, fmt.Errorf("resource data exceeds file size")
	}
	return img.data[offset : offset+size], nil
}

func sortedUint32Keys[V any](m map[uint32]V) []uint32 {
	keys := make([]uint32, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}
