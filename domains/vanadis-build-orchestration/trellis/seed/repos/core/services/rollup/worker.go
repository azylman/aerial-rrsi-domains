package rollup

type Worker struct{}

func (w *Worker) Aggregate(values []float64) float64 {
	var sum float64
	for _, v := range values {
		sum += v
	}
	return sum
}
