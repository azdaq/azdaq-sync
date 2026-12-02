// mkwinres writes the Windows resource object that gives azdaq-sync.exe its icon:
//
//	go run ./tools/mkwinres cmd/azdaq-sync/ui/icon.ico cmd/azdaq-sync/rsrc_windows_amd64.syso
//
// The Go linker links any *.syso file in the package folder, so no extra build step is
// needed afterwards. It uses only the standard library: the .ico (PNG images inside) is
// turned into RT_ICON + RT_GROUP_ICON resources inside a minimal COFF object file.
// Small sizes are stored as classic 32-bit bitmaps, which every part of Windows can draw;
// the 256-pixel image stays PNG, as Windows expects.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	langNeutral = 0x0409 // en-US, the conventional language for icons
)

type icon struct {
	size int    // pixels (width = height)
	data []byte // RT_ICON payload
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: mkwinres <icon.ico> <out.syso>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	check(err)
	icons, err := readICO(raw)
	check(err)
	check(os.WriteFile(os.Args[2], coff(resourceSection(icons)), 0o644))
	fmt.Printf("%s: %d icon sizes\n", os.Args[2], len(icons))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkwinres:", err)
		os.Exit(1)
	}
}

// readICO takes the PNG images out of an .ico file.
func readICO(b []byte) ([]icon, error) {
	if len(b) < 6 || binary.LittleEndian.Uint16(b[2:]) != 1 {
		return nil, fmt.Errorf("not an .ico file")
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	var out []icon
	for i := 0; i < n; i++ {
		e := b[6+16*i:]
		size, off := int(binary.LittleEndian.Uint32(e[8:])), int(binary.LittleEndian.Uint32(e[12:]))
		if off+size > len(b) {
			return nil, fmt.Errorf("icon %d runs past the end of the file", i)
		}
		pngBytes := b[off : off+size]
		img, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			return nil, fmt.Errorf("icon %d is not a PNG: %w", i, err)
		}
		w := img.Bounds().Dx()
		if w != img.Bounds().Dy() || w > 256 {
			return nil, fmt.Errorf("icon %d must be square and at most 256 px", i)
		}
		if w == 256 {
			out = append(out, icon{w, pngBytes})
		} else {
			out = append(out, icon{w, dib(img)})
		}
	}
	return out, nil
}

// dib encodes an image as an icon bitmap: BITMAPINFOHEADER, 32-bit BGRA rows bottom-up,
// then an (all zero) 1-bit mask; transparency comes from the alpha channel.
func dib(img image.Image) []byte {
	n := img.Bounds().Dx()
	rgba := image.NewNRGBA(image.Rect(0, 0, n, n))
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	var b bytes.Buffer
	le := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	maskRow := ((n + 31) / 32) * 4
	le(uint32(40))                // biSize
	le(int32(n))                  // biWidth
	le(int32(2 * n))              // biHeight: image + mask
	le(uint16(1))                 // biPlanes
	le(uint16(32))                // biBitCount
	le(uint32(0))                 // biCompression = BI_RGB
	le(uint32(n*n*4 + maskRow*n)) // biSizeImage
	le([4]uint32{})               // resolution, colours used / important
	for y := n - 1; y >= 0; y-- {
		for x := 0; x < n; x++ {
			p := rgba.NRGBAAt(x, y)
			b.Write([]byte{p.B, p.G, p.R, p.A})
		}
	}
	b.Write(make([]byte, maskRow*n))
	return b.Bytes()
}

// resourceSection lays out the .rsrc section: a three-level directory (type → id →
// language) followed by the data entries and the data. It returns the bytes and the
// offsets of every field that must hold an address (the linker fixes those up).
func resourceSection(icons []icon) (data []byte, relocs []uint32) {
	// Leaves in directory order: all RT_ICON entries (ids 1..n), then the group (id 1).
	type leaf struct {
		typ, id int
		data    []byte
	}
	var leaves []leaf
	for i, ic := range icons {
		leaves = append(leaves, leaf{rtIcon, i + 1, ic.data})
	}
	var grp bytes.Buffer
	binary.Write(&grp, binary.LittleEndian, [3]uint16{0, 1, uint16(len(icons))})
	for i, ic := range icons {
		grp.Write([]byte{byte(ic.size), byte(ic.size), 0, 0}) // 256 is written as 0
		binary.Write(&grp, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&grp, binary.LittleEndian, uint32(len(ic.data)))
		binary.Write(&grp, binary.LittleEndian, uint16(i+1))
	}
	leaves = append(leaves, leaf{rtGroupIcon, 1, grp.Bytes()})

	const dirHdr, dirEnt, dataEnt = 16, 8, 16
	n := len(icons)
	// Offsets of each table.
	root := 0
	typeIcon := root + dirHdr + 2*dirEnt
	typeGroup := typeIcon + dirHdr + n*dirEnt
	langStart := typeGroup + dirHdr + 1*dirEnt // one language table per leaf
	langSize := dirHdr + dirEnt
	entStart := langStart + len(leaves)*langSize
	blobStart := entStart + len(leaves)*dataEnt

	buf := make([]byte, blobStart)
	put16 := func(off int, v uint16) { binary.LittleEndian.PutUint16(buf[off:], v) }
	put32 := func(off int, v uint32) { binary.LittleEndian.PutUint32(buf[off:], v) }
	dir := func(off, ids int) { put16(off+14, uint16(ids)) } // NumberOfIdEntries; the rest is zero
	const subdir = 0x80000000

	dir(root, 2)
	put32(root+dirHdr, rtIcon)
	put32(root+dirHdr+4, subdir|uint32(typeIcon))
	put32(root+dirHdr+dirEnt, rtGroupIcon)
	put32(root+dirHdr+dirEnt+4, subdir|uint32(typeGroup))

	dir(typeIcon, n)
	dir(typeGroup, 1)
	for i, l := range leaves {
		lang := langStart + i*langSize
		ent := entStart + i*dataEnt
		// id entry in its type table
		idEntry := typeIcon + dirHdr + i*dirEnt
		if l.typ == rtGroupIcon {
			idEntry = typeGroup + dirHdr
		}
		put32(idEntry, uint32(l.id))
		put32(idEntry+4, subdir|uint32(lang))
		// language table → data entry
		dir(lang, 1)
		put32(lang+dirHdr, langNeutral)
		put32(lang+dirHdr+4, uint32(ent))
		// data entry: address (filled below, relocated by the linker), size
		for len(buf)%8 != 0 {
			buf = append(buf, 0)
		}
		put32(ent, uint32(len(buf)))
		put32(ent+4, uint32(len(l.data)))
		relocs = append(relocs, uint32(ent))
		buf = append(buf, l.data...)
	}
	for len(buf)%8 != 0 {
		buf = append(buf, 0)
	}
	return buf, relocs
}

// coff wraps the section in a COFF object file for x86-64 with one section (.rsrc),
// one relocation per data address and the single symbol those relocations refer to.
func coff(section []byte, relocs []uint32) []byte {
	const fileHdr, sectHdr, relocSize, symSize = 20, 40, 10, 18
	dataOff := fileHdr + sectHdr
	relocOff := dataOff + len(section)
	symOff := relocOff + len(relocs)*relocSize

	var b bytes.Buffer
	le := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	// IMAGE_FILE_HEADER
	le(uint16(0x8664)) // machine: AMD64
	le(uint16(1))      // sections
	le(uint32(0))      // timestamp (0 keeps builds reproducible)
	le(uint32(symOff))
	le(uint32(1)) // symbols
	le(uint16(0)) // optional header size
	le(uint16(0)) // characteristics
	// IMAGE_SECTION_HEADER
	b.Write([]byte(".rsrc\x00\x00\x00"))
	le(uint32(0)) // virtual size
	le(uint32(0)) // virtual address
	le(uint32(len(section)))
	le(uint32(dataOff))
	le(uint32(relocOff))
	le(uint32(0)) // line numbers
	le(uint16(len(relocs)))
	le(uint16(0))
	le(uint32(0x40000040)) // initialized data, readable
	b.Write(section)
	for _, r := range relocs {
		le(r)         // where
		le(uint32(0)) // symbol index
		le(uint16(3)) // IMAGE_REL_AMD64_ADDR32NB: address relative to the image base
	}
	// The symbol: the start of .rsrc
	b.Write([]byte(".rsrc\x00\x00\x00"))
	le(uint32(0))  // value
	le(int16(1))   // section number
	le(uint16(0))  // type
	b.WriteByte(3) // storage class: static
	b.WriteByte(0) // aux symbols
	le(uint32(4))  // empty string table (just its own length)
	return b.Bytes()
}
