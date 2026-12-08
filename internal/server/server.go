// Package server arma el servidor MCP: herramientas, recursos y prompts.
package server

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/facundogirardi/recordlayout/layout"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/facundogirardi/mainframe-data-mcp/ebcdic"
	"github.com/facundogirardi/mainframe-data-mcp/gogen"
	"github.com/facundogirardi/mainframe-data-mcp/jcl"
	"github.com/facundogirardi/mainframe-data-mcp/numeric"
	"github.com/facundogirardi/mainframe-data-mcp/record"
)

// Version del servidor (se pisa en el build con -ldflags).
var Version = "dev"

const maxInput = 200_000 // bytes por argumento de texto: protege la instancia pública

const instructions = `Herramientas para entender y migrar datos de mainframe (z/OS).
- copybook_layout: posiciones y tipos de un copybook COBOL o data area Natural.
- decode_record: decodifica un registro (hex o base64) campo por campo con su copybook.
- ebcdic_convert y packed_decimal: conversiones puntuales (EBCDIC, COMP-3).
- copybook_to_go: genera structs Go para el registro.
- analyze_jcl: pasos, programas, linaje de datasets, lint y diagrama Mermaid de un job.
Los importes se devuelven como texto decimal exacto, nunca como float.`

// New crea el servidor MCP con todas las herramientas registradas.
func New() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "mainframe-data-mcp", Title: "Mainframe Data MCP", Version: Version},
		&mcp.ServerOptions{Instructions: instructions})

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}

	mcp.AddTool(s, &mcp.Tool{Name: "copybook_layout", Title: "Diseño de registro",
		Description: "Calcula el diseño de registro de un copybook COBOL o data area Natural: nivel, campo, tipo, desde/hasta, longitud, OCCURS, REDEFINES y totales.",
		Annotations: readOnly}, copybookLayout)

	mcp.AddTool(s, &mcp.Tool{Name: "decode_record", Title: "Decodificar registro",
		Description: "Decodifica un registro de mainframe (hex o base64:...) campo por campo usando su copybook. Soporta EBCDIC y ASCII, COMP-3, zoned con signo y binarios. Devuelve valores exactos y el hex de cada campo.",
		Annotations: readOnly}, decodeRecord)

	mcp.AddTool(s, &mcp.Tool{Name: "ebcdic_convert", Title: "EBCDIC ↔ texto",
		Description: "Convierte bytes EBCDIC (hex) a texto o texto a EBCDIC (hex). Code pages: " + strings.Join(ebcdic.CodePages(), ", ") + ".",
		Annotations: readOnly}, ebcdicConvert)

	mcp.AddTool(s, &mcp.Tool{Name: "packed_decimal", Title: "COMP-3",
		Description: "Decodifica un empaquetado COMP-3 (hex) a número exacto, o codifica un número como COMP-3.",
		Annotations: readOnly}, packedDecimal)

	mcp.AddTool(s, &mcp.Tool{Name: "copybook_to_go", Title: "Copybook → Go",
		Description: "Genera structs de Go (gofmt) para un registro del copybook, con etiquetas json y mf:\"desde,longitud,tipo\". Los importes con decimales quedan como string exacto.",
		Annotations: readOnly}, copybookToGo)

	mcp.AddTool(s, &mcp.Tool{Name: "analyze_jcl", Title: "Analizar JCL",
		Description: "Analiza un job JCL de z/OS: pasos, programas y utilidades, DDs, linaje de datasets (quién crea, lee y borra), problemas de lint, documentación Markdown y diagrama Mermaid del flujo.",
		Annotations: readOnly}, analyzeJCL)

	addSamples(s)
	addPrompts(s)
	return s
}

func ptr[T any](v T) *T { return &v }

func checkSize(name, v string) error {
	if len(v) > maxInput {
		return fmt.Errorf("%s supera el máximo de %d bytes", name, maxInput)
	}
	return nil
}

// ---- copybook_layout

type LayoutIn struct {
	Copybook     string `json:"copybook" jsonschema:"fuente del copybook COBOL o data area / programa Natural"`
	Record       string `json:"record,omitempty" jsonschema:"nombre del registro (01) a devolver; vacío = todos"`
	Language     string `json:"language,omitempty" jsonschema:"cobol o natural; vacío = detectar"`
	ExpandOccurs bool   `json:"expand_occurs,omitempty" jsonschema:"desplegar cada ocurrencia de los OCCURS"`
}

type LayoutRecord struct {
	Name   string        `json:"registro"`
	Length int           `json:"longitud"`
	Fields []layout.Row  `json:"campos"`
	Totals layout.Totals `json:"totales"`
}

type LayoutOut struct {
	Language string         `json:"lenguaje"`
	Records  []LayoutRecord `json:"registros"`
	Warnings []string       `json:"advertencias,omitempty"`
}

func copybookLayout(_ context.Context, _ *mcp.CallToolRequest, in LayoutIn) (*mcp.CallToolResult, LayoutOut, error) {
	if err := checkSize("copybook", in.Copybook); err != nil {
		return nil, LayoutOut{}, err
	}
	_, rep, err := record.Layout(in.Copybook, record.Options{Language: in.Language})
	if err != nil {
		return nil, LayoutOut{}, err
	}
	out := LayoutOut{Language: rep.Language, Warnings: rep.Warnings}
	for _, r := range rep.Records {
		if in.Record != "" && !strings.EqualFold(r.Name, in.Record) {
			continue
		}
		out.Records = append(out.Records, LayoutRecord{Name: r.Name, Length: r.Length(), Fields: r.Flatten(in.ExpandOccurs), Totals: r.ComputeTotals()})
	}
	if len(out.Records) == 0 {
		return nil, LayoutOut{}, fmt.Errorf("no se encontró el registro %q", in.Record)
	}
	return nil, out, nil
}

// ---- decode_record

type DecodeIn struct {
	Copybook string `json:"copybook" jsonschema:"fuente del copybook (o data area Natural) que describe el registro"`
	Data     string `json:"data" jsonschema:"el registro en hexadecimal (se aceptan espacios) o como base64:<datos>"`
	Record   string `json:"record,omitempty" jsonschema:"nombre del 01 a usar; vacío = el primero"`
	Encoding string `json:"encoding,omitempty" jsonschema:"ebcdic (por defecto) o ascii"`
	CodePage string `json:"codepage,omitempty" jsonschema:"code page EBCDIC: cp037 (por defecto), cp1047 o cp1140"`
}

func decodeRecord(_ context.Context, _ *mcp.CallToolRequest, in DecodeIn) (*mcp.CallToolResult, *record.Result, error) {
	if err := checkSize("copybook", in.Copybook); err != nil {
		return nil, nil, err
	}
	if err := checkSize("data", in.Data); err != nil {
		return nil, nil, err
	}
	data, err := record.ParseData(in.Data)
	if err != nil {
		return nil, nil, err
	}
	res, err := record.Decode(in.Copybook, data, record.Options{Record: in.Record, Encoding: in.Encoding, CodePage: in.CodePage})
	if err != nil {
		return nil, nil, err
	}
	return nil, res, nil
}

// ---- ebcdic_convert

type EbcdicIn struct {
	Direction string `json:"direction" jsonschema:"to_text (hex EBCDIC → texto) o to_ebcdic (texto → hex EBCDIC)"`
	Value     string `json:"value" jsonschema:"hex EBCDIC o texto, según direction"`
	CodePage  string `json:"codepage,omitempty" jsonschema:"cp037 (por defecto), cp1047 o cp1140"`
}

type EbcdicOut struct {
	Result   string `json:"resultado"`
	CodePage string `json:"codepage"`
	Bytes    int    `json:"bytes"`
}

func ebcdicConvert(_ context.Context, _ *mcp.CallToolRequest, in EbcdicIn) (*mcp.CallToolResult, EbcdicOut, error) {
	if err := checkSize("value", in.Value); err != nil {
		return nil, EbcdicOut{}, err
	}
	cp := in.CodePage
	if cp == "" {
		cp = ebcdic.Default
	}
	switch strings.ToLower(in.Direction) {
	case "to_text":
		b, err := record.ParseData(in.Value)
		if err != nil {
			return nil, EbcdicOut{}, err
		}
		s, err := ebcdic.Decode(b, cp)
		return nil, EbcdicOut{Result: s, CodePage: cp, Bytes: len(b)}, err
	case "to_ebcdic":
		b, err := ebcdic.Encode(in.Value, cp)
		return nil, EbcdicOut{Result: strings.ToUpper(hex.EncodeToString(b)), CodePage: cp, Bytes: len(b)}, err
	}
	return nil, EbcdicOut{}, fmt.Errorf("direction debe ser to_text o to_ebcdic")
}

// ---- packed_decimal

type PackedIn struct {
	Operation string `json:"operation" jsonschema:"decode (hex → número) o encode (número → hex)"`
	Hex       string `json:"hex,omitempty" jsonschema:"bytes COMP-3 en hex, para decode"`
	Value     string `json:"value,omitempty" jsonschema:"número decimal (ej. -1234.56), para encode"`
	Digits    int    `json:"digits,omitempty" jsonschema:"dígitos totales del PIC (ej. S9(11)V99 = 13), para encode"`
	Scale     int    `json:"scale,omitempty" jsonschema:"decimales implícitos (la V del PIC)"`
	Signed    *bool  `json:"signed,omitempty" jsonschema:"PIC con S (por defecto true), para encode"`
}

type PackedOut struct {
	Value string `json:"valor"`
	Hex   string `json:"hex"`
	Bytes int    `json:"bytes"`
}

func packedDecimal(_ context.Context, _ *mcp.CallToolRequest, in PackedIn) (*mcp.CallToolResult, PackedOut, error) {
	if in.Scale < 0 || in.Scale > 31 || in.Digits < 0 || in.Digits > 31 {
		return nil, PackedOut{}, fmt.Errorf("digits y scale deben estar entre 0 y 31")
	}
	switch strings.ToLower(in.Operation) {
	case "decode":
		b, err := record.ParseData(in.Hex)
		if err != nil {
			return nil, PackedOut{}, err
		}
		if len(b) > 16 {
			return nil, PackedOut{}, fmt.Errorf("un COMP-3 tiene como máximo 16 bytes")
		}
		v, err := numeric.DecodePacked(b, in.Scale)
		return nil, PackedOut{Value: v, Hex: strings.ToUpper(hex.EncodeToString(b)), Bytes: len(b)}, err
	case "encode":
		digits := in.Digits
		if digits == 0 {
			digits = 15
		}
		signed := in.Signed == nil || *in.Signed
		b, err := numeric.EncodePacked(in.Value, digits, in.Scale, signed)
		if err != nil {
			return nil, PackedOut{}, err
		}
		return nil, PackedOut{Value: in.Value, Hex: strings.ToUpper(hex.EncodeToString(b)), Bytes: len(b)}, nil
	}
	return nil, PackedOut{}, fmt.Errorf("operation debe ser decode o encode")
}

// ---- copybook_to_go

type GoIn struct {
	Copybook string `json:"copybook" jsonschema:"fuente del copybook COBOL o data area Natural"`
	Record   string `json:"record,omitempty" jsonschema:"nombre del 01; vacío = el primero"`
	Package  string `json:"package,omitempty" jsonschema:"nombre del paquete Go (por defecto registros)"`
}

type GoOut struct {
	Record string `json:"registro"`
	Length int    `json:"longitud"`
	Code   string `json:"codigo"`
}

func copybookToGo(_ context.Context, _ *mcp.CallToolRequest, in GoIn) (*mcp.CallToolResult, GoOut, error) {
	if err := checkSize("copybook", in.Copybook); err != nil {
		return nil, GoOut{}, err
	}
	rec, _, err := record.Layout(in.Copybook, record.Options{Record: in.Record})
	if err != nil {
		return nil, GoOut{}, err
	}
	code, err := gogen.Generate(rec, gogen.Options{Package: in.Package})
	if err != nil {
		return nil, GoOut{}, err
	}
	out := GoOut{Record: rec.Name, Length: rec.Length(), Code: code}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "```go\n" + code + "```"}}}, out, nil
}

// ---- analyze_jcl

type JCLIn struct {
	JCL string `json:"jcl" jsonschema:"texto completo del job JCL"`
}

type JCLOut struct {
	Job      *jcl.Job    `json:"job"`
	Lineage  []jcl.Usage `json:"linaje"`
	Issues   []string    `json:"problemas"`
	Markdown string      `json:"markdown"`
	Mermaid  string      `json:"mermaid"`
}

func analyzeJCL(_ context.Context, _ *mcp.CallToolRequest, in JCLIn) (*mcp.CallToolResult, JCLOut, error) {
	if err := checkSize("jcl", in.JCL); err != nil {
		return nil, JCLOut{}, err
	}
	if strings.TrimSpace(in.JCL) == "" {
		return nil, JCLOut{}, fmt.Errorf("jcl vacío")
	}
	job := jcl.Parse(in.JCL)
	issues := jcl.Lint(job)
	if issues == nil {
		issues = []string{}
	}
	return nil, JCLOut{Job: job, Lineage: jcl.Lineage(job), Issues: issues, Markdown: jcl.Markdown(job), Mermaid: jcl.Mermaid(job)}, nil
}
