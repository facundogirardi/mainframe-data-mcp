// Package record decodifica registros de mainframe campo por campo a partir de su
// diseño (copybook COBOL o data area Natural), usando el parser de recordlayout.
package record

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/facundogirardi/recordlayout/analyze"
	"github.com/facundogirardi/recordlayout/layout"

	"github.com/facundogirardi/mainframe-data-mcp/ebcdic"
	"github.com/facundogirardi/mainframe-data-mcp/numeric"
)

// Field es el valor decodificado de un campo elemental.
type Field struct {
	Path      string `json:"campo"`
	Type      string `json:"tipo"`
	Format    string `json:"formato,omitempty"`
	Start     int    `json:"desde"`
	End       int    `json:"hasta"`
	Length    int    `json:"longitud"`
	Value     string `json:"valor"`
	Hex       string `json:"hex"`
	Redefines bool   `json:"es_redefine,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Result es el registro decodificado.
type Result struct {
	Record       string   `json:"registro"`
	Language     string   `json:"lenguaje"`
	LayoutLength int      `json:"longitud_diseno"`
	DataLength   int      `json:"longitud_datos"`
	Encoding     string   `json:"encoding"`
	Fields       []Field  `json:"campos"`
	Warnings     []string `json:"advertencias,omitempty"`
}

// Options controla la decodificación.
type Options struct {
	Record   string // nombre del 01 / estructura a usar; vacío = el primero
	Encoding string // "ebcdic" (por defecto) o "ascii"
	CodePage string // code page EBCDIC (cp037 por defecto)
	Language string // "cobol", "natural" o vacío para detectar
}

// ParseData acepta un registro en hexadecimal (con o sin espacios) o en base64 ("base64:...").
func ParseData(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "base64:"); ok {
		return base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
	}
	clean := strings.NewReplacer(" ", "", "\n", "", "\r", "", "\t", "").Replace(s)
	b, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("los datos deben estar en hexadecimal o como base64:...: %w", err)
	}
	return b, nil
}

// Layout parsea el diseño y devuelve el registro elegido.
func Layout(src string, opt Options) (*layout.Record, *analyze.Report, error) {
	rep, err := analyze.Run(src, opt.Language, analyze.Library{})
	if err != nil {
		return nil, nil, err
	}
	if len(rep.Records) == 0 {
		return nil, rep, fmt.Errorf("el fuente no tiene diseños de registro")
	}
	if opt.Record == "" {
		return rep.Records[0], rep, nil
	}
	var names []string
	for _, r := range rep.Records {
		if strings.EqualFold(r.Name, opt.Record) {
			return r, rep, nil
		}
		names = append(names, r.Name)
	}
	return nil, rep, fmt.Errorf("no existe el registro %q (hay: %s)", opt.Record, strings.Join(names, ", "))
}

// Decode decodifica data según el diseño src.
func Decode(src string, data []byte, opt Options) (*Result, error) {
	rec, rep, err := Layout(src, opt)
	if err != nil {
		return nil, err
	}
	enc := strings.ToLower(opt.Encoding)
	if enc == "" {
		enc = "ebcdic"
	}
	if enc != "ebcdic" && enc != "ascii" {
		return nil, fmt.Errorf("encoding %q inválido (ebcdic o ascii)", opt.Encoding)
	}
	res := &Result{
		Record:       rec.Name,
		Language:     rep.Language,
		LayoutLength: rec.Length(),
		DataLength:   len(data),
		Encoding:     enc,
		Warnings:     append([]string(nil), rep.Warnings...),
	}
	if len(data) != rec.Length() {
		res.Warnings = append(res.Warnings, fmt.Sprintf("el registro tiene %d bytes y el diseño %d", len(data), rec.Length()))
	}
	inRedefine := map[string]bool{}
	prefix := rec.Name + "."
	for _, row := range rec.Flatten(true) {
		row.Path = strings.TrimPrefix(row.Path, prefix)
		redef := row.Redefines != "" || inRedefine[parent(row.Path)]
		if redef {
			inRedefine[row.Path] = true
		}
		if row.Type == layout.TypeGroup || row.Type == layout.TypeView || row.Length == 0 {
			continue
		}
		f := Field{
			Path: row.Path, Type: row.Type, Format: row.Format,
			Start: row.Start, End: row.Start + row.Length - 1, Length: row.Length, Redefines: redef,
		}
		if f.End > len(data) {
			f.Error = "el registro termina antes que el campo"
			res.Fields = append(res.Fields, f)
			continue
		}
		raw := data[row.Start-1 : f.End]
		f.Hex = strings.ToUpper(hex.EncodeToString(raw))
		v, err := decodeField(row, raw, enc, opt.CodePage)
		if err != nil {
			f.Error = err.Error()
		}
		f.Value = v
		res.Fields = append(res.Fields, f)
	}
	return res, nil
}

func parent(path string) string {
	if i := strings.LastIndex(path, "."); i >= 0 {
		return path[:i]
	}
	return ""
}

func decodeField(row layout.Row, raw []byte, enc, cp string) (string, error) {
	switch row.Type {
	case layout.TypePacked:
		return numeric.DecodePacked(raw, row.Decimals)
	case layout.TypeZoned:
		return numeric.DecodeZoned(raw, row.Decimals, enc == "ebcdic")
	case layout.TypeBinary, layout.TypeInteger:
		return numeric.DecodeBinary(raw, row.Signed || row.Type == layout.TypeInteger, row.Decimals)
	case layout.TypeFloat, layout.TypeIndex:
		return "", fmt.Errorf("tipo %s: se informa solo el hex", row.Type)
	}
	if enc == "ascii" {
		return strings.TrimRight(string(raw), " "), nil
	}
	s, err := ebcdic.Decode(raw, cp)
	return strings.TrimRight(s, " "), err
}
