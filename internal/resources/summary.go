package resources

import (
	"fmt"
	"slices"
)

func (o *Answer) summarize() {
	c := o.Coverage
	format := "Observed %d of %d requested cells. Empty %d, missing %d, conflicts %d."
	o.Note = "Only the requested cells in checked files are covered. Series and units are operator declarations. Disagreements are withheld."
	switch o.Request.Language {
	case "ru":
		format = "Получено значений из проверенных файлов — %d из %d. Пустых ячеек — %d, отсутствующих записей — %d, конфликтов — %d."
		o.Note = "Покрытие относится к запрошенным ячейкам. Сопоставимость рядов и единицы указал оператор. При расхождениях значение не выбрано."
	case "ca":
		format = "S'han observat %d de %d cel·les demanades. Buides %d, absents %d, conflictes %d."
		o.Note = "La cobertura es limita a les cel·les sol·licitades dels fitxers comprovats. L'operador declara les sèries i les unitats. Els conflictes queden sense resoldre."
	case "es":
		format = "Se han observado %d de %d celdas solicitadas. Vacías %d, ausentes %d, conflictos %d."
		o.Note = "La cobertura se limita a las celdas solicitadas de los archivos verificados. El operador declara las series y las unidades. Los conflictos quedan sin resolver."
	}
	o.Text = fmt.Sprintf(format, c.Observed, c.Requested, c.Empty, c.Missing, c.Conflicts)
	if c.Unassessed > 0 {
		o.Text = map[string]string{"ru": "Выберите один из подходящих рядов. Покрытие ещё не проверено.", "es": "Elija una serie. La cobertura sigue sin comprobar.", "ca": "Trieu una sèrie. La cobertura queda pendent de comprovació."}[o.Request.Language]
		if o.Text == "" {
			o.Text = "Choose a series before checking coverage."
		}
	}
	switch {
	case c.Conflicts > 0:
		o.NextAction = "review_conflicts"
	case o.Status == "covered":
		o.NextAction = "inspect_evidence"
	case slices.Contains(o.Issues, "acquisition_available"):
		o.NextAction = "preview_acquire_resources"
	case len(o.Sources) == 0:
		o.NextAction = "review_series"
	default:
		o.NextAction = "review_missing_coverage"
	}
}
