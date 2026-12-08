// Package jcl parsea JCL de z/OS (jobs, pasos EXEC y DDs), calcula el linaje de
// datasets, aplica reglas de lint y genera documentación (Markdown y Mermaid).
//
// Es tolerante a errores: lo que no entiende lo reporta como advertencia.
package jcl

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Utilities describe las utilidades IBM más comunes.
var Utilities = map[string]string{
	"IEFBR14":  "No hace nada; se usa para crear o borrar datasets mediante DISP.",
	"SORT":     "DFSORT: ordena, filtra, une y reformatea registros.",
	"ICEMAN":   "DFSORT: ordena, filtra, une y reformatea registros.",
	"SYNCSORT": "Syncsort: ordena, filtra, une y reformatea registros.",
	"ICETOOL":  "Utilidad de DFSORT para varias operaciones sobre datasets en un solo paso.",
	"IDCAMS":   "Access Method Services: define, borra, copia e imprime datasets VSAM y no VSAM.",
	"IEBGENER": "Copia datasets secuenciales o los imprime.",
	"IEBCOPY":  "Copia, comprime y fusiona datasets particionados (PDS/PDSE).",
	"IEBCOMPR": "Compara dos datasets secuenciales o particionados.",
	"IKJEFT01": "Ejecuta TSO en batch; habitual para programas DB2 (DSN RUN) y REXX.",
	"IKJEFT1B": "Ejecuta TSO en batch; habitual para programas DB2 (DSN RUN) y REXX.",
	"DSNUTILB": "Utilidades de DB2: LOAD, UNLOAD, REORG, RUNSTATS, COPY.",
	"ADARUN":   "Ejecuta utilidades o programas batch de ADABAS.",
	"NATBATCH": "Ejecuta programas Natural en batch.",
	"FTP":      "Transfiere archivos por FTP.",
	"IRXJCL":   "Ejecuta un exec REXX en batch.",
	"DFSRRC00": "Región batch de IMS.",
}

// DD es una sentencia DD.
type DD struct {
	Name   string            `json:"nombre"`
	Params map[string]string `json:"parametros"`
	Line   int               `json:"linea"`
	DSN    string            `json:"dsn,omitempty"`
	Disp   [3]string         `json:"disp"`
}

// Instream indica si el DD trae datos en línea (DD * o DD DATA).
func (d *DD) Instream() bool {
	_, a := d.Params["*"]
	_, b := d.Params["DATA"]
	return a || b
}

// Step es un paso EXEC.
type Step struct {
	Name        string            `json:"nombre"`
	Program     string            `json:"programa,omitempty"`
	Proc        string            `json:"proc,omitempty"`
	Description string            `json:"descripcion,omitempty"`
	Params      map[string]string `json:"parametros"`
	Comments    []string          `json:"comentarios,omitempty"`
	DDs         []*DD             `json:"dds"`
	Line        int               `json:"linea"`
}

// Job es un job completo.
type Job struct {
	Name     string            `json:"nombre,omitempty"`
	Params   map[string]string `json:"parametros"`
	Steps    []*Step           `json:"pasos"`
	Warnings []string          `json:"advertencias,omitempty"`
}

var (
	stmtRE = regexp.MustCompile(`(?i)^//([A-Z0-9$#@.]{0,17})\s+(\S+)\s*(.*)$`)
	nameRE = regexp.MustCompile(`^[A-Z$#@][A-Z0-9$#@]{0,7}$`)
)

// SplitOperands separa por comas respetando paréntesis y comillas simples.
func SplitOperands(text string) []string {
	var out []string
	var buf strings.Builder
	depth, quoted := 0, false
	for _, ch := range text {
		switch {
		case ch == '\'':
			quoted = !quoted
		case !quoted && ch == '(':
			depth++
		case !quoted && ch == ')':
			depth--
		}
		if ch == ',' && depth == 0 && !quoted {
			out = append(out, strings.TrimSpace(buf.String()))
			buf.Reset()
			continue
		}
		buf.WriteRune(ch)
	}
	if s := strings.TrimSpace(buf.String()); s != "" {
		out = append(out, s)
	}
	return out
}

// ParseParams convierte "PGM=X,DISP=(NEW,CATLG)" en un mapa. Los posicionales quedan con valor vacío.
func ParseParams(text string) map[string]string {
	params := map[string]string{}
	for _, op := range SplitOperands(text) {
		if k, v, ok := strings.Cut(op, "="); ok {
			params[strings.ToUpper(strings.TrimSpace(k))] = strings.TrimSpace(v)
		} else if op != "" {
			params[strings.ToUpper(op)] = ""
		}
	}
	return params
}

// stripOperands quita el comentario que sigue a los operandos.
func stripOperands(rest string) string {
	quoted := false
	for i, ch := range rest {
		if ch == '\'' {
			quoted = !quoted
		} else if ch == ' ' && !quoted {
			return rest[:i]
		}
	}
	return rest
}

type stmt struct {
	line    int
	comment bool
	text    string
}

func logical(text string) []stmt {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []stmt
	inStream, endsOnSlashes := false, false
	delimiter := "/*"
	cut := func(s string) string {
		if len(s) > 72 {
			s = s[:72] // 73-80: números de secuencia
		}
		return strings.TrimRight(s, " \t")
	}
	for i := 0; i < len(lines); {
		raw := cut(lines[i])
		lineno := i + 1
		i++
		if inStream {
			if strings.HasPrefix(raw, delimiter) {
				inStream = false
				continue
			}
			if endsOnSlashes && strings.HasPrefix(raw, "//") {
				inStream = false
			} else {
				continue
			}
		}
		if !strings.HasPrefix(raw, "//") {
			continue
		}
		if strings.HasPrefix(raw, "//*") {
			out = append(out, stmt{lineno, true, strings.TrimSpace(raw[3:])})
			continue
		}
		m := stmtRE.FindStringSubmatch(raw)
		if m == nil {
			if strings.TrimSpace(raw) != "//" {
				out = append(out, stmt{lineno, false, raw})
			}
			continue
		}
		operands := stripOperands(m[3])
		for strings.HasSuffix(operands, ",") && i < len(lines) {
			next := cut(lines[i])
			if !strings.HasPrefix(next, "//") || strings.HasPrefix(next, "//*") {
				break
			}
			i++
			cont := stripOperands(strings.TrimLeft(next[2:], " "))
			if cont == "" {
				break
			}
			operands += cont
		}
		out = append(out, stmt{lineno, false, strings.TrimRight(fmt.Sprintf("//%s %s %s", m[1], m[2], operands), " ")})
		if strings.EqualFold(m[2], "DD") {
			p := ParseParams(operands)
			_, star := p["*"]
			_, data := p["DATA"]
			if star || data {
				inStream, endsOnSlashes = true, star
				delimiter = strings.Trim(p["DLM"], "'")
				if delimiter == "" {
					delimiter = "/*"
				}
			}
		}
	}
	return out
}

func disp(params map[string]string) [3]string {
	raw := params["DISP"]
	var parts []string
	if raw != "" {
		for _, p := range strings.Split(strings.Trim(raw, "()"), ",") {
			parts = append(parts, strings.ToUpper(strings.TrimSpace(p)))
		}
	}
	for len(parts) < 3 {
		parts = append(parts, "")
	}
	status := parts[0]
	if status == "" {
		status = "NEW"
	}
	normal := parts[1]
	if normal == "" {
		if status == "OLD" || status == "SHR" || status == "MOD" {
			normal = "KEEP"
		} else {
			normal = "DELETE"
		}
	}
	abnormal := parts[2]
	if abnormal == "" {
		abnormal = normal
	}
	return [3]string{status, normal, abnormal}
}

// Parse parsea un job JCL.
func Parse(text string) *Job {
	job := &Job{Params: map[string]string{}}
	var pending []string
	var cur *Step
	for _, s := range logical(text) {
		if s.comment {
			if s.text != "" {
				pending = append(pending, s.text)
			}
			continue
		}
		m := stmtRE.FindStringSubmatch(s.text)
		if m == nil {
			job.Warnings = append(job.Warnings, fmt.Sprintf("línea %d: sentencia no reconocida", s.line))
			continue
		}
		name, op := strings.ToUpper(m[1]), strings.ToUpper(m[2])
		params := ParseParams(stripOperands(m[3]))
		switch op {
		case "JOB":
			job.Name, job.Params = name, params
		case "EXEC":
			prog, proc := strings.ToUpper(params["PGM"]), strings.ToUpper(params["PROC"])
			if prog == "" && proc == "" {
				for _, op := range SplitOperands(stripOperands(m[3])) {
					if !strings.Contains(op, "=") {
						proc = strings.ToUpper(op)
						break
					}
				}
			}
			if name == "" {
				name = fmt.Sprintf("(sin nombre, línea %d)", s.line)
			}
			cur = &Step{Name: name, Program: prog, Proc: proc, Description: Utilities[prog], Params: params, Comments: pending, Line: s.line}
			pending = nil
			job.Steps = append(job.Steps, cur)
		case "DD":
			dd := &DD{Name: name, Params: params, Line: s.line}
			dd.DSN = strings.ToUpper(params["DSN"])
			if dd.DSN == "" {
				dd.DSN = strings.ToUpper(params["DSNAME"])
			}
			dd.Disp = disp(params)
			if cur == nil {
				if name != "JOBLIB" && name != "JOBCAT" {
					job.Warnings = append(job.Warnings, fmt.Sprintf("línea %d: DD %s fuera de un paso", s.line, name))
				}
				continue
			}
			if name == "" && len(cur.DDs) > 0 {
				dd.Name = cur.DDs[len(cur.DDs)-1].Name // concatenación
			}
			cur.DDs = append(cur.DDs, dd)
		case "PROC", "PEND", "SET", "INCLUDE", "JCLLIB", "IF", "ELSE", "ENDIF", "OUTPUT", "CNTL", "ENDCNTL":
		default:
			job.Warnings = append(job.Warnings, fmt.Sprintf("línea %d: operación desconocida %s", s.line, op))
		}
	}
	return job
}

// Usage indica en qué pasos se crea, lee o borra un dataset.
type Usage struct {
	Dataset   string   `json:"dataset"`
	CreatedIn []string `json:"creado_en,omitempty"`
	ReadIn    []string `json:"leido_en,omitempty"`
	DeletedIn []string `json:"borrado_en,omitempty"`
}

// Lineage devuelve el linaje de los datasets permanentes (ignora temporales &&).
func Lineage(job *Job) []Usage {
	idx := map[string]*Usage{}
	var order []string
	for _, st := range job.Steps {
		for _, dd := range st.DDs {
			if dd.DSN == "" || strings.HasPrefix(dd.DSN, "&&") {
				continue
			}
			u := idx[dd.DSN]
			if u == nil {
				u = &Usage{Dataset: dd.DSN}
				idx[dd.DSN] = u
				order = append(order, dd.DSN)
			}
			ref := st.Name + "." + dd.Name
			if dd.Disp[0] == "NEW" {
				u.CreatedIn = append(u.CreatedIn, ref)
			} else {
				u.ReadIn = append(u.ReadIn, ref)
			}
			if dd.Disp[1] == "DELETE" && dd.Disp[0] != "NEW" {
				u.DeletedIn = append(u.DeletedIn, ref)
			}
		}
	}
	out := make([]Usage, 0, len(order))
	for _, k := range order {
		out = append(out, *idx[k])
	}
	return out
}

// Lint aplica reglas de buenas prácticas y errores frecuentes.
func Lint(job *Job) []string {
	issues := append([]string(nil), job.Warnings...)
	if job.Name == "" {
		issues = append(issues, "falta la sentencia JOB")
	}
	seen := map[string]bool{}
	for _, st := range job.Steps {
		if !nameRE.MatchString(st.Name) {
			issues = append(issues, st.Name+": nombre de paso inválido (1-8 caracteres, empieza con letra o $#@)")
		}
		if seen[st.Name] {
			issues = append(issues, st.Name+": nombre de paso duplicado")
		}
		seen[st.Name] = true
		if st.Program != "" && len(st.DDs) == 0 && st.Program != "IEFBR14" {
			issues = append(issues, fmt.Sprintf("%s: el programa %s no tiene DDs", st.Name, st.Program))
		}
		for _, dd := range st.DDs {
			_, dummy := dd.Params["DUMMY"]
			_, sysout := dd.Params["SYSOUT"]
			if dd.Instream() || dummy || sysout || dd.DSN == "" {
				continue
			}
			ref := st.Name + "." + dd.Name
			if _, ok := dd.Params["DISP"]; !ok {
				issues = append(issues, fmt.Sprintf("%s: %s sin DISP (por defecto NEW,DELETE)", ref, dd.DSN))
			}
			temp := strings.HasPrefix(dd.DSN, "&&")
			_, space := dd.Params["SPACE"]
			_, like := dd.Params["LIKE"]
			if dd.Disp[0] == "NEW" && !temp && !space && !like {
				issues = append(issues, fmt.Sprintf("%s: dataset nuevo %s sin SPACE", ref, dd.DSN))
			}
			if dd.Disp[0] == "OLD" && dd.Disp[1] == "DELETE" && !temp {
				issues = append(issues, fmt.Sprintf("%s: %s se borra al terminar el paso; verificar", ref, dd.DSN))
			}
		}
	}
	return issues
}

// Markdown documenta el job.
func Markdown(job *Job) string {
	var b strings.Builder
	name := job.Name
	if name == "" {
		name = "(sin nombre)"
	}
	fmt.Fprintf(&b, "# Job %s\n\n", name)
	for _, st := range job.Steps {
		target := st.Program
		if target == "" && st.Proc != "" {
			target = "PROC " + st.Proc
		}
		fmt.Fprintf(&b, "## Paso %s — %s\n", st.Name, target)
		if st.Description != "" {
			fmt.Fprintf(&b, "_%s_\n", st.Description)
		}
		for _, c := range st.Comments {
			fmt.Fprintf(&b, "> %s\n", c)
		}
		if len(st.DDs) > 0 {
			b.WriteString("\n| DD | Dataset | DISP |\n|---|---|---|\n")
			for _, dd := range st.DDs {
				dsn, d := dd.DSN, "-"
				if dsn != "" {
					d = strings.Join(dd.Disp[:], ",")
				} else if dd.Instream() {
					dsn = "(instream)"
				} else {
					keys := make([]string, 0, len(dd.Params))
					for k := range dd.Params {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					dsn = strings.Join(keys, ", ")
				}
				fmt.Fprintf(&b, "| %s | %s | %s |\n", dd.Name, dsn, d)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Mermaid dibuja el flujo de datos del job: pasos (rectángulos) y datasets (cilindros).
func Mermaid(job *Job) string {
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	ids := map[string]string{}
	id := func(ds string) string {
		if v, ok := ids[ds]; ok {
			return v
		}
		v := fmt.Sprintf("D%d", len(ids)+1)
		ids[ds] = v
		fmt.Fprintf(&b, "  %s[(\"%s\")]\n", v, ds)
		return v
	}
	for i, st := range job.Steps {
		label := st.Name
		if st.Program != "" {
			label += "<br/>" + st.Program
		} else if st.Proc != "" {
			label += "<br/>PROC " + st.Proc
		}
		sid := fmt.Sprintf("S%d", i+1)
		fmt.Fprintf(&b, "  %s[\"%s\"]\n", sid, label)
		if i > 0 {
			fmt.Fprintf(&b, "  S%d -.-> %s\n", i, sid)
		}
		for _, dd := range st.DDs {
			if dd.DSN == "" {
				continue
			}
			d := id(dd.DSN)
			if dd.Disp[0] == "NEW" || dd.Disp[0] == "MOD" {
				fmt.Fprintf(&b, "  %s -->|%s| %s\n", sid, dd.Name, d)
			} else {
				fmt.Fprintf(&b, "  %s -->|%s| %s\n", d, dd.Name, sid)
			}
		}
	}
	return b.String()
}
