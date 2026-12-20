package fonts

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/image/font/sfnt"
)

// ErrInvalidFont means a file is not a readable TTF, OTF, or TTC font.
var ErrInvalidFont = errors.New("invalid font")

// Info is the metadata read from the first face of a font file.
type Info struct {
	Family string
	Faces  int
	Format string
}

// Inspect parses a TTF, OTF, or TTC file and returns its first face's family name.
func Inspect(data []byte) (info Info, err error) {
	defer func() {
		if recover() != nil {
			info = Info{}
			err = ErrInvalidFont
		}
	}()
	if len(data) < 12 {
		return Info{}, ErrInvalidFont
	}

	format := "ttf"
	if string(data[:4]) == "ttcf" {
		format = "ttc"
		coll, parseErr := sfnt.ParseCollection(data)
		if parseErr != nil {
			return Info{}, fmt.Errorf("%w: %v", ErrInvalidFont, parseErr)
		}
		if coll.NumFonts() < 1 {
			return Info{}, ErrInvalidFont
		}
		face, faceErr := coll.Font(0)
		if faceErr != nil {
			return Info{}, fmt.Errorf("%w: %v", ErrInvalidFont, faceErr)
		}
		family, familyErr := faceFamily(face)
		if familyErr != nil {
			return Info{}, familyErr
		}
		return Info{Family: family, Faces: coll.NumFonts(), Format: format}, nil
	}

	if string(data[:4]) == "OTTO" {
		format = "otf"
	}
	face, parseErr := sfnt.Parse(data)
	if parseErr != nil {
		return Info{}, fmt.Errorf("%w: %v", ErrInvalidFont, parseErr)
	}
	family, familyErr := faceFamily(face)
	if familyErr != nil {
		return Info{}, familyErr
	}
	return Info{Family: family, Faces: 1, Format: format}, nil
}

func faceFamily(face *sfnt.Font) (string, error) {
	if face.UnitsPerEm() <= 0 || face.NumGlyphs() <= 0 {
		return "", ErrInvalidFont
	}
	var buf sfnt.Buffer
	for _, id := range []sfnt.NameID{sfnt.NameIDTypographicFamily, sfnt.NameIDFamily} {
		name, err := face.Name(&buf, id)
		if err != nil {
			continue
		}
		name = cleanFontName(name)
		if name != "" {
			return name, nil
		}
	}
	return "", fmt.Errorf("%w: missing family name", ErrInvalidFont)
}

func cleanFontName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	runes := []rune(name)
	if len(runes) > 120 {
		name = string(runes[:120])
	}
	return name
}
