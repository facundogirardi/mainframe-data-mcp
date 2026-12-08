package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := New().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (map[string]any, *mcp.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out map[string]any
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(b, &out)
	}
	return out, res
}

func TestListTools(t *testing.T) {
	cs := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range res.Tools {
		names[tl.Name] = true
		if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
			t.Errorf("%s debería ser read-only", tl.Name)
		}
	}
	for _, n := range []string{"copybook_layout", "decode_record", "ebcdic_convert", "packed_decimal", "copybook_to_go", "analyze_jcl"} {
		if !names[n] {
			t.Errorf("falta la herramienta %s", n)
		}
	}
}

func TestDecodeSample(t *testing.T) {
	cs := connect(t)
	out, res := call(t, cs, "decode_record", map[string]any{"copybook": SampleCopybook, "data": SampleRecord})
	if res.IsError {
		t.Fatalf("error: %v", res.Content)
	}
	if out["longitud_datos"].(float64) != 143 {
		t.Fatalf("longitud: %v", out["longitud_datos"])
	}
	vals := map[string]string{}
	for _, f := range out["campos"].([]any) {
		m := f.(map[string]any)
		vals[m["campo"].(string)], _ = m["valor"].(string)
	}
	if vals["CLI-SALDO"] != "-1520.75" || vals["CLI-NOMBRE"] != "GIRARDI FACUNDO" || vals["CLI-CUENTAS(1).CTA-TIPO"] != "A" {
		t.Errorf("valores: %v", vals)
	}
	if len(res.Content) == 0 {
		t.Error("debería incluir contenido de texto para clientes sin structuredContent")
	}
}

func TestOtrasHerramientas(t *testing.T) {
	cs := connect(t)
	out, _ := call(t, cs, "packed_decimal", map[string]any{"operation": "decode", "hex": "0000000152075D", "scale": 2})
	if out["valor"] != "-1520.75" {
		t.Errorf("packed decode: %v", out)
	}
	out, _ = call(t, cs, "ebcdic_convert", map[string]any{"direction": "to_ebcdic", "value": "HOLA"})
	if out["resultado"] != "C8D6D3C1" {
		t.Errorf("ebcdic: %v", out)
	}
	out, _ = call(t, cs, "copybook_layout", map[string]any{"copybook": SampleCopybook})
	if regs := out["registros"].([]any); len(regs) != 1 || regs[0].(map[string]any)["longitud"].(float64) != 143 {
		t.Errorf("layout: %v", out)
	}
	out, res := call(t, cs, "copybook_to_go", map[string]any{"copybook": SampleCopybook, "package": "x"})
	if !strings.Contains(out["codigo"].(string), "type RegCliente struct") || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "```go") {
		t.Errorf("gogen: %v", out)
	}
	out, _ = call(t, cs, "analyze_jcl", map[string]any{"jcl": SampleJCL})
	if !strings.Contains(out["mermaid"].(string), "flowchart") || len(out["job"].(map[string]any)["pasos"].([]any)) != 3 {
		t.Errorf("jcl: %v", out)
	}
}

func TestErroresComoResultado(t *testing.T) {
	cs := connect(t)
	_, res := call(t, cs, "packed_decimal", map[string]any{"operation": "decode", "hex": "12"})
	if !res.IsError {
		t.Error("un COMP-3 con signo inválido debería devolver isError")
	}
	_, res = call(t, cs, "decode_record", map[string]any{"copybook": strings.Repeat("x", maxInput+1), "data": "00"})
	if !res.IsError {
		t.Error("una entrada enorme debería rechazarse")
	}
}

func TestPrompts(t *testing.T) {
	cs := connect(t)
	r, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "migrar_copybook_a_go", Arguments: map[string]string{"copybook": SampleCopybook}})
	if err != nil || !strings.Contains(r.Messages[0].Content.(*mcp.TextContent).Text, "copybook_to_go") {
		t.Fatalf("prompt: %v %v", r, err)
	}
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "mainframe://samples/CLIENTE.hex"})
	if err != nil || rr.Contents[0].Text != SampleRecord {
		t.Fatalf("resource: %v", err)
	}
}
