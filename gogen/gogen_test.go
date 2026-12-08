package gogen

import (
	"os"
	"strings"
	"testing"

	"github.com/facundogirardi/recordlayout/cobol"
)

func TestGenerate(t *testing.T) {
	src, err := os.ReadFile("../testdata/CLIENTE.cpy")
	if err != nil {
		t.Fatal(err)
	}
	res := cobol.Parse(string(src), nil)
	code, err := Generate(res.Records[0], Options{Package: "clientes"})
	if err != nil {
		t.Fatalf("%v\n%s", err, code)
	}
	flat := strings.Join(strings.Fields(code), " ")
	for _, want := range []string{
		"package clientes",
		"type RegCliente struct",
		"CliNumero uint64",
		"CliSaldo string",
		`mf:"41,7,empaquetado,2"`,
		"CliCuentas [5]CliCuentas",
		"type CliCuentas struct",
		"CliCantCuentas int32",
		"REDEFINES CLI-FECHA-ALTA",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("falta %q en:\n%s", want, code)
		}
	}
	if strings.Contains(strings.ToLower(code), "filler") {
		t.Error("los FILLER no deberían generarse")
	}
}

func TestGoName(t *testing.T) {
	for in, want := range map[string]string{"CLI-NUMERO": "CliNumero", "#SALDO-ACT": "SaldoAct", "1ER-CAMPO": "F1erCampo"} {
		if got := GoName(in); got != want {
			t.Errorf("GoName(%q) = %q, quiero %q", in, got, want)
		}
	}
}
