package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	rtIcon          = 3
	rtGroupIcon     = 14
	rtVersion       = 16
	rtManifest      = 24
	versionCodePage = 1200
)

type resourceType struct {
	lang  uint16
	items map[uint16][]byte
}

type resourceTable map[uint16]resourceType

func buildSyso(cfg appConfig, wr winresFile, iconsDir, goarch, version, exeName string) ([]byte, error) {
	arch, ok := map[string]struct{ machine, relocation uint16 }{
		"amd64": {0x8664, 0x0003},
		"arm64": {0xAA64, 0x0002},
		"386":   {0x014C, 0x0007},
	}[goarch]
	if !ok {
		return nil, fmt.Errorf("no Windows resources for %s", goarch)
	}
	table, err := buildWindowsResources(cfg, wr, iconsDir, version, exeName)
	if err != nil {
		return nil, err
	}
	return encodeCOFF(arch.machine, arch.relocation, table), nil
}

func buildWindowsResources(cfg appConfig, wr winresFile, iconsDir, version, exeName string) (resourceTable, error) {
	table := resourceTable{}
	if err := addGroupIconResources(table, wr.GroupIcon, iconsDir); err != nil {
		return nil, err
	}
	if err := addManifestResources(table, cfg, wr.Manifest, version, exeName); err != nil {
		return nil, err
	}
	if err := addVersionResources(table, cfg, wr.Version, version, exeName); err != nil {
		return nil, err
	}
	return table, nil
}

func addGroupIconResources(table resourceTable, groups map[string]map[string][]string, iconsDir string) error {
	groupKey, languages, err := singleEntry(groups, "RT_GROUP_ICON")
	if err != nil {
		return err
	}
	groupID, err := parseResourceID(groupKey, "RT_GROUP_ICON")
	if err != nil {
		return err
	}
	langKey, files, err := singleEntry(languages, "RT_GROUP_ICON "+groupKey)
	if err != nil {
		return err
	}
	lang, err := parseLanguageID(langKey, "RT_GROUP_ICON "+groupKey)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("RT_GROUP_ICON %s has no icon files", groupKey)
	}
	images := make([]pngImage, 0, len(files))
	iconItems := make(map[uint16][]byte, len(files))
	for i, name := range files {
		if name == "" || filepath.Base(name) != name {
			return fmt.Errorf("RT_GROUP_ICON %s: icon file %q must be a bare filename", groupKey, name)
		}
		img, err := loadIconPNG(filepath.Join(iconsDir, name))
		if err != nil {
			return err
		}
		images = append(images, img)
		iconItems[uint16(i+1)] = img.data
	}
	table[rtIcon] = resourceType{lang: lang, items: iconItems}
	table[rtGroupIcon] = resourceType{lang: lang, items: map[uint16][]byte{groupID: encodeGroupIcon(images)}}
	return nil
}

func addManifestResources(table resourceTable, cfg appConfig, manifests map[string]map[string]manifestSpec, version, exeName string) error {
	manifestKey, languages, err := singleEntry(manifests, "RT_MANIFEST")
	if err != nil {
		return err
	}
	manifestID, err := parseResourceID(manifestKey, "RT_MANIFEST")
	if err != nil {
		return err
	}
	langKey, spec, err := singleEntry(languages, "RT_MANIFEST "+manifestKey)
	if err != nil {
		return err
	}
	lang, err := parseLanguageID(langKey, "RT_MANIFEST "+manifestKey)
	if err != nil {
		return err
	}
	manifest, err := renderWindowsManifest(cfg, spec, version, exeName)
	if err != nil {
		return err
	}
	if err := validateManifestXML([]byte(manifest)); err != nil {
		return fmt.Errorf("generated manifest is invalid: %w", err)
	}
	table[rtManifest] = resourceType{lang: lang, items: map[uint16][]byte{manifestID: []byte(manifest)}}
	return nil
}

func addVersionResources(table resourceTable, cfg appConfig, versions map[string]map[string]versionResSpec, version, exeName string) error {
	versionKey, languages, err := singleEntry(versions, "RT_VERSION")
	if err != nil {
		return err
	}
	versionID, err := parseResourceID(versionKey, "RT_VERSION")
	if err != nil {
		return err
	}
	langKey, spec, err := singleEntry(languages, "RT_VERSION "+versionKey)
	if err != nil {
		return err
	}
	lang, err := parseLanguageID(langKey, "RT_VERSION "+versionKey)
	if err != nil {
		return err
	}
	infoKey, stringsTable, err := singleEntry(spec.Info, "RT_VERSION "+versionKey+" info")
	if err != nil {
		return err
	}
	infoLang, err := parseLanguageID(infoKey, "RT_VERSION "+versionKey+" info")
	if err != nil {
		return err
	}
	info, err := renderVersionInfo(cfg, stringsTable, infoLang, version, exeName)
	if err != nil {
		return err
	}
	table[rtVersion] = resourceType{lang: lang, items: map[uint16][]byte{versionID: info}}
	return nil
}

func encodeCOFF(machine, relocation uint16, table resourceTable) []byte {
	types := sortedKeys(table)
	dirSize := func(n int) int { return 16 + 8*n }
	size := dirSize(len(types))
	count := 0
	for _, t := range types {
		items := table[t].items
		size += dirSize(len(items)) + len(items)*dirSize(1)
		count += len(items)
	}
	entriesAt := size
	dataAt := entriesAt + 16*count

	raw := make([]byte, dataAt)
	le := binary.LittleEndian
	writeDirCount := func(at, n int) {
		le.PutUint16(raw[at+14:], uint16(n))
	}
	var relocs []uint32
	var data bytes.Buffer
	writeDirCount(0, len(types))
	next := dirSize(len(types))
	entry := entriesAt
	for i, t := range types {
		le.PutUint32(raw[16+8*i:], uint32(t))
		le.PutUint32(raw[16+8*i+4:], uint32(next)|0x80000000)
		items := table[t].items
		ids := sortedKeys(items)
		idDir := next
		writeDirCount(idDir, len(ids))
		next += dirSize(len(ids))
		for j, id := range ids {
			le.PutUint32(raw[idDir+16+8*j:], uint32(id))
			le.PutUint32(raw[idDir+16+8*j+4:], uint32(next)|0x80000000)
			writeDirCount(next, 1)
			le.PutUint32(raw[next+16:], uint32(table[t].lang))
			le.PutUint32(raw[next+20:], uint32(entry))
			next += dirSize(1)

			for data.Len()%8 != 0 {
				data.WriteByte(0)
			}
			le.PutUint32(raw[entry:], uint32(dataAt+data.Len()))
			le.PutUint32(raw[entry+4:], uint32(len(items[id])))
			relocs = append(relocs, uint32(entry))
			entry += 16
			data.Write(items[id])
		}
	}
	raw = append(raw, data.Bytes()...)
	for len(raw)%4 != 0 {
		raw = append(raw, 0)
	}

	var out bytes.Buffer
	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(raw)
	symbolsAt := relocAt + 10*len(relocs)
	_ = binary.Write(&out, le, struct {
		Machine, Sections                   uint16
		Time, Symbols, SymbolCount          uint32
		OptionalHeaderSize, Characteristics uint16
	}{machine, 1, 0, uint32(symbolsAt), 1, 0, 0})
	_ = binary.Write(&out, le, struct {
		Name                                        [8]byte
		VirtualSize, VirtualAddress, RawSize, RawAt uint32
		RelocAt, LineNumbersAt                      uint32
		Relocs, LineNumbers                         uint16
		Characteristics                             uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(raw)), uint32(rawAt), uint32(relocAt), 0, uint16(len(relocs)), 0, 0x40000040})
	out.Write(raw)
	for _, r := range relocs {
		_ = binary.Write(&out, le, r)
		_ = binary.Write(&out, le, uint32(0))
		_ = binary.Write(&out, le, relocation)
	}
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, le, uint32(0))
	_ = binary.Write(&out, le, uint16(1))
	_ = binary.Write(&out, le, uint16(0))
	out.Write([]byte{3, 0})
	_ = binary.Write(&out, le, uint32(4))
	return out.Bytes()
}

func sortedKeys[V any](m map[uint16]V) []uint16 {
	keys := make([]uint16, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func parseVersion(v string) [4]uint16 {
	var out [4]uint16
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	v, _, _ = strings.Cut(v, "-")
	for i, part := range strings.SplitN(v, ".", 4) {
		n, _ := strconv.Atoi(part)
		if n < 0 {
			n = 0
		}
		if n > 0xffff {
			n = 0xffff
		}
		out[i] = uint16(n)
	}
	return out
}

func fourPartVersion(v [4]uint16) string {
	return fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3])
}

func renderWindowsManifest(cfg appConfig, spec manifestSpec, version, exeName string) (string, error) {
	identityName := cfg.expandTokens(spec.Identity.Name, version, exeName)
	if identityName == "" {
		identityName = cfg.Identifier
	}
	identityName = sanitizeAssemblyName(identityName)
	supportedOS, err := supportedOSGUID(spec.MinimumOS)
	if err != nil {
		return "", err
	}
	level, err := executionLevelValue(spec.ExecutionLevel)
	if err != nil {
		return "", err
	}
	dpiAware, dpiAwareness, err := dpiManifestValues(spec.DPIAwareness)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n")
	b.WriteString("<assembly xmlns=\"urn:schemas-microsoft-com:asm.v1\" manifestVersion=\"1.0\">\n")
	fmt.Fprintf(&b, "  <assemblyIdentity type=\"win32\" name=\"%s\" version=\"%s\" processorArchitecture=\"*\"/>\n",
		xmlEscape(identityName), fourPartVersion(parseVersion(version)))
	if spec.UseCommonControlsV6 {
		b.WriteString("  <dependency>\n")
		b.WriteString("    <dependentAssembly>\n")
		b.WriteString("      <assemblyIdentity type=\"win32\" name=\"Microsoft.Windows.Common-Controls\" version=\"6.0.0.0\" processorArchitecture=\"*\" publicKeyToken=\"6595b64144ccf1df\" language=\"*\"/>\n")
		b.WriteString("    </dependentAssembly>\n")
		b.WriteString("  </dependency>\n")
	}
	b.WriteString("  <compatibility xmlns=\"urn:schemas-microsoft-com:compatibility.v1\">\n")
	b.WriteString("    <application>\n")
	fmt.Fprintf(&b, "      <supportedOS Id=\"%s\"/>\n", supportedOS)
	b.WriteString("    </application>\n")
	b.WriteString("  </compatibility>\n")
	b.WriteString("  <trustInfo xmlns=\"urn:schemas-microsoft-com:asm.v3\">\n")
	b.WriteString("    <security>\n")
	b.WriteString("      <requestedPrivileges>\n")
	fmt.Fprintf(&b, "        <requestedExecutionLevel level=\"%s\" uiAccess=\"%t\"/>\n", level, spec.UIAccess)
	b.WriteString("      </requestedPrivileges>\n")
	b.WriteString("    </security>\n")
	b.WriteString("  </trustInfo>\n")
	if dpiAware != "" || dpiAwareness != "" || spec.LongPathAware {
		b.WriteString("  <application xmlns=\"urn:schemas-microsoft-com:asm.v3\">\n")
		b.WriteString("    <windowsSettings>\n")
		if dpiAware != "" {
			fmt.Fprintf(&b, "      <dpiAware xmlns=\"http://schemas.microsoft.com/SMI/2005/WindowsSettings\">%s</dpiAware>\n", dpiAware)
		}
		if dpiAwareness != "" {
			fmt.Fprintf(&b, "      <dpiAwareness xmlns=\"http://schemas.microsoft.com/SMI/2016/WindowsSettings\">%s</dpiAwareness>\n", dpiAwareness)
		}
		if spec.LongPathAware {
			b.WriteString("      <longPathAware xmlns=\"http://schemas.microsoft.com/SMI/2016/WindowsSettings\">true</longPathAware>\n")
		}
		b.WriteString("      <activeCodePage xmlns=\"http://schemas.microsoft.com/SMI/2019/WindowsSettings\">UTF-8</activeCodePage>\n")
		b.WriteString("    </windowsSettings>\n")
		b.WriteString("  </application>\n")
	}
	b.WriteString("</assembly>\n")
	return b.String(), nil
}

func xmlEscape(value string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}

func sanitizeAssemblyName(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "app"
	}
	return b.String()
}

func supportedOSGUID(minimumOS string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(minimumOS)) {
	case "", "win10", "win11":
		return "{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}", nil
	case "win8.1":
		return "{1f676c76-80e1-4239-95bb-83d0f6d0da78}", nil
	case "win8":
		return "{4a2f28e3-53b9-4441-ba9c-d69d4a4a6e38}", nil
	case "win7":
		return "{35138b9a-5d96-4fbd-8e2d-a2440225f93a}", nil
	case "winvista", "vista":
		return "{e2011457-1546-43c5-a5fe-008deee3d3f0}", nil
	default:
		return "", fmt.Errorf("unsupported minimum-os %q", minimumOS)
	}
}

func executionLevelValue(level string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "as invoker", "asinvoker":
		return "asInvoker", nil
	case "highest available", "highestavailable":
		return "highestAvailable", nil
	case "require administrator", "requireadministrator":
		return "requireAdministrator", nil
	default:
		return "", fmt.Errorf("unsupported execution-level %q", level)
	}
}

func dpiManifestValues(awareness string) (string, string, error) {
	switch strings.ToLower(strings.TrimSpace(awareness)) {
	case "":
		return "", "", nil
	case "unaware":
		return "false", "", nil
	case "system":
		return "true", "", nil
	case "per monitor":
		return "true/pm", "PerMonitor", nil
	case "per monitor v2":
		return "true/pm", "PerMonitorV2", nil
	default:
		return "", "", fmt.Errorf("unsupported dpi-awareness %q", awareness)
	}
}

func validateManifestXML(data []byte) error {
	var doc struct {
		XMLName xml.Name
		Body    []byte `xml:",innerxml"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc.XMLName.Local != "assembly" {
		return fmt.Errorf("manifest root element is %q, want assembly", doc.XMLName.Local)
	}
	return nil
}

func renderVersionInfo(cfg appConfig, specInfo map[string]string, lang uint16, version, exeName string) ([]byte, error) {
	v := parseVersion(version)
	fixed := make([]byte, 52)
	le := binary.LittleEndian
	le.PutUint32(fixed[0:], 0xFEEF04BD)
	le.PutUint32(fixed[4:], 0x00010000)
	le.PutUint32(fixed[8:], uint32(v[0])<<16|uint32(v[1]))
	le.PutUint32(fixed[12:], uint32(v[2])<<16|uint32(v[3]))
	copy(fixed[16:24], fixed[8:16])
	le.PutUint32(fixed[24:], 0x3F)
	le.PutUint32(fixed[32:], 0x00040004)
	le.PutUint32(fixed[36:], 1)

	values := make(map[string]string, len(specInfo))
	for key, value := range specInfo {
		values[key] = cfg.expandTokens(value, version, exeName)
	}
	defaults := map[string]string{
		"CompanyName":      cfg.Publisher,
		"FileDescription":  cfg.displayName(),
		"FileVersion":      version,
		"InternalName":     exeName,
		"LegalCopyright":   cfg.Copyright,
		"OriginalFilename": exeName,
		"ProductName":      cfg.displayName(),
		"ProductVersion":   version,
	}
	for key, value := range defaults {
		if _, exists := values[key]; !exists {
			values[key] = value
		}
	}
	standardOrder := []string{
		"CompanyName", "FileDescription", "FileVersion", "InternalName",
		"LegalCopyright", "OriginalFilename", "ProductName", "ProductVersion",
	}
	seen := make(map[string]bool, len(values))
	ordered := make([]string, 0, len(values))
	for _, key := range standardOrder {
		if _, ok := values[key]; ok {
			ordered = append(ordered, key)
			seen[key] = true
		}
	}
	extra := make([]string, 0)
	for key := range values {
		if !seen[key] {
			extra = append(extra, key)
		}
	}
	slices.Sort(extra)
	ordered = append(ordered, extra...)

	var table []verNode
	for _, key := range ordered {
		value := values[key]
		if value == "" {
			continue
		}
		text := utf16.Encode([]rune(value + "\x00"))
		encoded := make([]byte, 2*len(text))
		for i, u := range text {
			le.PutUint16(encoded[2*i:], u)
		}
		table = append(table, verNode{key: key, text: true, value: encoded, valueLen: len(text)})
	}
	langTable := verNode{
		key:      fmt.Sprintf("%04x%04x", lang, versionCodePage),
		text:     true,
		children: table,
	}
	translation := make([]byte, 4)
	le.PutUint16(translation[0:], lang)
	le.PutUint16(translation[2:], versionCodePage)
	root := verNode{
		key:      "VS_VERSION_INFO",
		value:    fixed,
		valueLen: len(fixed),
		children: []verNode{
			{key: "StringFileInfo", text: true, children: []verNode{langTable}},
			{key: "VarFileInfo", text: true, children: []verNode{{key: "Translation", value: translation, valueLen: len(translation)}}},
		},
	}
	return root.encode(), nil
}

type verNode struct {
	key      string
	text     bool
	value    []byte
	valueLen int
	children []verNode
}

func (n verNode) encode() []byte {
	b := make([]byte, 6)
	for _, u := range utf16.Encode([]rune(n.key + "\x00")) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	pad := func() {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	pad()
	b = append(b, n.value...)
	for _, child := range n.children {
		pad()
		b = append(b, child.encode()...)
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], uint16(n.valueLen))
	if n.text {
		binary.LittleEndian.PutUint16(b[4:], 1)
	}
	return b
}
