package server

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/facundogirardi/mainframe-data-mcp/ebcdic"
	"github.com/facundogirardi/mainframe-data-mcp/numeric"
)

// SampleCopybook es el maestro de clientes de ejemplo (143 bytes).
const SampleCopybook = `      ******************************************************************
      * CLIENTE - MAESTRO DE CLIENTES                                  *
      * LRECL=143                                                      *
      ******************************************************************
       01  REG-CLIENTE.
           05 CLI-NUMERO          PIC 9(10).
           05 CLI-NOMBRE          PIC X(30).
           05 CLI-SALDO           PIC S9(11)V99 COMP-3.
           05 CLI-FECHA-ALTA.
              10 CLI-ANIO         PIC 9(4).
              10 CLI-MES          PIC 9(2).
              10 CLI-DIA          PIC 9(2).
           05 CLI-FECHA-NUM REDEFINES CLI-FECHA-ALTA
                                  PIC 9(8).
           05 CLI-CANT-CUENTAS    PIC S9(4) COMP.
           05 CLI-CUENTAS OCCURS 5 TIMES.
              10 CTA-NUMERO       PIC X(12).
              10 CTA-TIPO         PIC X.
                 88 CTA-CAJA-AHORRO     VALUE 'A'.
                 88 CTA-CUENTA-CORRIENTE VALUE 'C'.
           05 CLI-IMPORTE-ED      PIC ZZZ,ZZ9.99-.
           05 FILLER              PIC X(10).
`

// SampleJCL es un job batch típico: sort, programa de negocio y backup.
const SampleJCL = `//CLID010 JOB (CTA),'ACTUALIZA CLIENTES',CLASS=A,MSGCLASS=X
//*
//* ORDENA LAS NOVEDADES DEL DIA POR NUMERO DE CLIENTE
//*
//SORT01   EXEC PGM=SORT
//SORTIN   DD DSN=PROD.CLI.NOVEDAD.DIARIA,DISP=SHR
//SORTOUT  DD DSN=&&NOVSORT,DISP=(NEW,PASS),SPACE=(CYL,(5,5))
//SYSOUT   DD SYSOUT=*
//SYSIN    DD *
  SORT FIELDS=(1,10,CH,A)
/*
//*
//* APLICA LAS NOVEDADES AL MAESTRO DE CLIENTES
//*
//ACTUAL02 EXEC PGM=CLIP001
//NOVEDAD  DD DSN=&&NOVSORT,DISP=(OLD,DELETE)
//MAESTRO  DD DSN=PROD.CLI.MAESTRO,DISP=OLD
//RECHAZOS DD DSN=PROD.CLI.RECHAZOS.D0001,DISP=(NEW,CATLG,DELETE)
//LISTADO  DD SYSOUT=*
//*
//* BACKUP DEL MAESTRO ACTUALIZADO
//*
//BACKUP03 EXEC PGM=IEBGENER
//SYSUT1   DD DSN=PROD.CLI.MAESTRO,DISP=SHR
//SYSUT2   DD DSN=BKP.CLI.MAESTRO.G0001,DISP=(NEW,CATLG,DELETE),
//            SPACE=(CYL,(50,10),RLSE)
//SYSPRINT DD SYSOUT=*
//SYSIN    DD DUMMY
`

// SampleRecord es un registro EBCDIC (cp037) de REG-CLIENTE, en hex.
var SampleRecord = buildSampleRecord()

func buildSampleRecord() string {
	var b []byte
	text := func(s string, n int) {
		e, err := ebcdic.Encode(fmt.Sprintf("%-*s", n, s), ebcdic.Default)
		if err != nil {
			panic(err)
		}
		b = append(b, e...)
	}
	text("0000012345", 10)
	text("GIRARDI FACUNDO", 30)
	p, err := numeric.EncodePacked("-1520.75", 13, 2, true)
	if err != nil {
		panic(err)
	}
	b = append(b, p...)
	text("20190315", 8)
	b = append(b, 0x00, 0x02) // CLI-CANT-CUENTAS = 2
	text("400012345678A", 13)
	text("400087654321C", 13)
	for i := 0; i < 3; i++ {
		text("", 13)
	}
	text("  1,520.75-", 11)
	text("", 10)
	return strings.ToUpper(hex.EncodeToString(b))
}

func addSamples(s *mcp.Server) {
	add := func(uri, name, desc, mime, text string) {
		s.AddResource(&mcp.Resource{URI: uri, Name: name, Description: desc, MIMEType: mime},
			func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: mime, Text: text}}}, nil
			})
	}
	add("mainframe://samples/CLIENTE.cpy", "CLIENTE.cpy", "Copybook de ejemplo: maestro de clientes (143 bytes) con COMP-3, COMP, REDEFINES y OCCURS.", "text/x-cobol", SampleCopybook)
	add("mainframe://samples/CLIENTE.hex", "CLIENTE.hex", "Un registro EBCDIC (cp037) de REG-CLIENTE en hexadecimal, para probar decode_record.", "text/plain", SampleRecord)
	add("mainframe://samples/CLID010.jcl", "CLID010.jcl", "Job JCL de ejemplo: SORT, programa de negocio y backup con IEBGENER.", "text/x-jcl", SampleJCL)
}

func addPrompts(s *mcp.Server) {
	s.AddPrompt(&mcp.Prompt{
		Name:        "migrar_copybook_a_go",
		Title:       "Migrar un copybook a Go",
		Description: "Guía al agente para documentar un copybook, generar el struct Go y validar la decodificación con un registro real.",
		Arguments: []*mcp.PromptArgument{
			{Name: "copybook", Description: "fuente del copybook", Required: true},
			{Name: "registro_hex", Description: "un registro real en hex para validar (opcional)"},
		},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		cb := req.Params.Arguments["copybook"]
		if strings.TrimSpace(cb) == "" {
			return nil, fmt.Errorf("falta el argumento copybook")
		}
		steps := `Sos un ingeniero de modernización de mainframe. Con el copybook de abajo:
1. Usá copybook_layout y explicá el registro en una tabla (campo, tipo, desde-hasta, observaciones). Señalá REDEFINES, OCCURS e importes.
2. Usá copybook_to_go para generar el struct y proponé cómo manejar los importes (tipo decimal exacto, nunca float64).
3. `
		if hx := strings.TrimSpace(req.Params.Arguments["registro_hex"]); hx != "" {
			steps += "Usá decode_record con este registro y verificá que cada valor tenga sentido para su campo:\n" + hx + "\n"
		} else {
			steps += "Si el usuario tiene un registro real, pedile el hex y validalo con decode_record.\n"
		}
		steps += "4. Listá riesgos de la migración (signos, code page, fechas, campos FILLER, REDEFINES).\n\nCopybook:\n```cobol\n" + cb + "\n```"
		return &mcp.GetPromptResult{
			Description: "Migración de copybook a Go",
			Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: steps}}},
		}, nil
	})

	s.AddPrompt(&mcp.Prompt{
		Name:        "documentar_job_jcl",
		Title:       "Documentar un job JCL",
		Description: "Pide al agente documentar un job: propósito, pasos, linaje de datos, riesgos y equivalente cloud-native.",
		Arguments:   []*mcp.PromptArgument{{Name: "jcl", Description: "texto del job", Required: true}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		j := req.Params.Arguments["jcl"]
		if strings.TrimSpace(j) == "" {
			return nil, fmt.Errorf("falta el argumento jcl")
		}
		text := "Usá analyze_jcl con el job de abajo y escribí: 1) qué hace el job en lenguaje de negocio, 2) el flujo de datos (incluí el diagrama Mermaid), 3) los problemas de lint y su riesgo, 4) cómo se implementaría en GCP (Cloud Run Jobs, Workflows, Cloud Storage, BigQuery).\n\n```jcl\n" + j + "\n```"
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: text}}}}, nil
	})
}
