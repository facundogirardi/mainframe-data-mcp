package record

import (
	"os"
	"strings"
	"testing"

	"github.com/facundogirardi/mainframe-data-mcp/ebcdic"
	"github.com/facundogirardi/mainframe-data-mcp/numeric"
)

func sample(t *testing.T) (string, []byte) {
	t.Helper()
	cb, err := os.ReadFile("../testdata/CLIENTE.cpy")
	if err != nil {
		t.Fatal(err)
	}
	var b []byte
	text := func(s string) {
		e, err := ebcdic.Encode(s, "")
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, e...)
	}
	text("0000012345")
	text("GIRARDI FACUNDO" + strings.Repeat(" ", 15))
	p, _ := numeric.EncodePacked("-1520.75", 13, 2, true)
	b = append(b, p...)
	text("20190315")
	b = append(b, 0x00, 0x02)
	text("400012345678A400087654321C" + strings.Repeat(" ", 39))
	text("  1,520.75-" + strings.Repeat(" ", 10))
	return string(cb), b
}

func TestDecode(t *testing.T) {
	cb, data := sample(t)
	res, err := Decode(cb, data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Record != "REG-CLIENTE" || res.LayoutLength != 143 || res.DataLength != 143 {
		t.Fatalf("cabecera inesperada: %+v", res)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("advertencias: %v", res.Warnings)
	}
	want := map[string]string{
		"CLI-NUMERO":                "12345",
		"CLI-NOMBRE":                "GIRARDI FACUNDO",
		"CLI-SALDO":                 "-1520.75",
		"CLI-FECHA-ALTA.CLI-ANIO":   "2019",
		"CLI-FECHA-NUM":             "20190315",
		"CLI-CANT-CUENTAS":          "2",
		"CLI-CUENTAS(2).CTA-NUMERO": "400087654321",
		"CLI-CUENTAS(2).CTA-TIPO":   "C",
		"CLI-IMPORTE-ED":            "  1,520.75-",
	}
	got := map[string]Field{}
	for _, f := range res.Fields {
		got[f.Path] = f
		if f.Error != "" {
			t.Errorf("%s: %s", f.Path, f.Error)
		}
	}
	for k, v := range want {
		if got[k].Value != v {
			t.Errorf("%s = %q, quiero %q", k, got[k].Value, v)
		}
	}
	if !got["CLI-FECHA-NUM"].Redefines || got["CLI-NOMBRE"].Redefines {
		t.Error("marca de REDEFINES incorrecta")
	}
	if f := got["CLI-SALDO"]; f.Start != 41 || f.End != 47 || f.Hex != "0000000152075D" {
		t.Errorf("CLI-SALDO posiciones/hex: %+v", f)
	}
}

func TestDecodeRegistroCorto(t *testing.T) {
	cb, data := sample(t)
	res, err := Decode(cb, data[:50], Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) == 0 {
		t.Error("debería advertir la diferencia de longitud")
	}
	last := res.Fields[len(res.Fields)-1]
	if last.Error == "" {
		t.Error("el último campo debería informar que el registro terminó")
	}
}

func TestOpcionesInvalidas(t *testing.T) {
	cb, data := sample(t)
	if _, err := Decode(cb, data, Options{Record: "NO-EXISTE"}); err == nil {
		t.Error("registro inexistente debería fallar")
	}
	if _, err := Decode(cb, data, Options{Encoding: "utf16"}); err == nil {
		t.Error("encoding inválido debería fallar")
	}
}

func TestParseData(t *testing.T) {
	b, err := ParseData("C1 C2\nC3")
	if err != nil || len(b) != 3 {
		t.Fatalf("hex con espacios: %v %v", b, err)
	}
	b, err = ParseData("base64:wcLD")
	if err != nil || len(b) != 3 || b[0] != 0xC1 {
		t.Fatalf("base64: % X %v", b, err)
	}
	if _, err := ParseData("ZZ"); err == nil {
		t.Error("hex inválido debería fallar")
	}
}
