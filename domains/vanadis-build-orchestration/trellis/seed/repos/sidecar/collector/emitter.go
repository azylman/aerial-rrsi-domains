package collector

type Emitter struct{}

func (e *Emitter) Emit(metric string, val float64) error {
	return nil
}
