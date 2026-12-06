package hud

type MetricsView struct{}

func (m *MetricsView) Render(label string, val float64) string {
	return label
}
