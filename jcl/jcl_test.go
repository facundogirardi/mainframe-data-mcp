package jcl

import (
	"strings"
	"testing"
)

const job = `//CLID010 JOB (CTA),'ACTUALIZA',CLASS=A
//* ORDENA NOVEDADES
//SORT01   EXEC PGM=SORT
//SORTIN   DD DSN=PROD.NOV,DISP=SHR
//SORTOUT  DD DSN=&&TMP,DISP=(NEW,PASS)
//SYSIN    DD *
  SORT FIELDS=(1,10,CH,A)
//STEP2    EXEC PGM=CLIP001,PARM='A,B'
//IN       DD DSN=&&TMP,DISP=(OLD,DELETE)
//MAESTRO  DD DSN=PROD.MAESTRO,DISP=OLD
//SALIDA   DD DSN=PROD.SALIDA,DISP=(NEW,CATLG,DELETE),
//            SPACE=(CYL,(1,1))
//NOSPACE  DD DSN=PROD.SIN.SPACE,DISP=(NEW,CATLG)
//         DD DSN=PROD.CONCAT,DISP=SHR
//BORRA    EXEC PGM=IEFBR14
//DD1      DD DSN=PROD.VIEJO,DISP=(OLD,DELETE)
//STEP2    EXEC MIPROC
`

func TestParse(t *testing.T) {
	j := Parse(job)
	if j.Name != "CLID010" || len(j.Steps) != 4 {
		t.Fatalf("job %q con %d pasos", j.Name, len(j.Steps))
	}
	s := j.Steps[0]
	if s.Program != "SORT" || s.Description == "" || len(s.Comments) != 1 || len(s.DDs) != 3 {
		t.Errorf("paso SORT01: %+v", s)
	}
	s2 := j.Steps[1]
	if s2.Params["PARM"] != "'A,B'" {
		t.Errorf("PARM con coma entre comillas: %q", s2.Params["PARM"])
	}
	if s2.DDs[2].Params["SPACE"] == "" {
		t.Error("la continuación debería sumar SPACE al DD SALIDA")
	}
	if s2.DDs[4].Name != "NOSPACE" {
		t.Errorf("DD concatenado debería heredar el nombre: %q", s2.DDs[4].Name)
	}
	if j.Steps[3].Proc != "MIPROC" {
		t.Errorf("EXEC MIPROC: %+v", j.Steps[3])
	}
}

func TestLineageYLint(t *testing.T) {
	j := Parse(job)
	lin := Lineage(j)
	byDS := map[string]Usage{}
	for _, u := range lin {
		byDS[u.Dataset] = u
	}
	if _, ok := byDS["&&TMP"]; ok {
		t.Error("los temporales no van en el linaje")
	}
	if u := byDS["PROD.SALIDA"]; len(u.CreatedIn) != 1 || u.CreatedIn[0] != "STEP2.SALIDA" {
		t.Errorf("PROD.SALIDA: %+v", u)
	}
	if u := byDS["PROD.VIEJO"]; len(u.DeletedIn) != 1 {
		t.Errorf("PROD.VIEJO debería borrarse: %+v", u)
	}
	issues := strings.Join(Lint(j), "\n")
	for _, want := range []string{"STEP2: nombre de paso duplicado", "PROD.SIN.SPACE sin SPACE", "PROD.VIEJO se borra"} {
		if !strings.Contains(issues, want) {
			t.Errorf("falta %q en lint:\n%s", want, issues)
		}
	}
	md := Markdown(j)
	if !strings.Contains(md, "## Paso SORT01 — SORT") || !strings.Contains(md, "(instream)") {
		t.Errorf("markdown:\n%s", md)
	}
	mm := Mermaid(j)
	if !strings.HasPrefix(mm, "flowchart LR") || !strings.Contains(mm, `[("PROD.SALIDA")]`) {
		t.Errorf("mermaid:\n%s", mm)
	}
}
