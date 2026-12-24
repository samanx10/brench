package loadtest

// Histograms returns copies of the run's merged latency histogram (from the
// intended start for constant-rate runs) and service-time histogram (from the
// actual send). Callers that combine several runs, such as `brench vs` merging
// its rounds, merge these instead of averaging percentiles. Both are nil
// before the engine has started.
func (e *Engine) Histograms() (latency, service *Histogram) {
	if e.rec == nil {
		return nil, nil
	}
	t := e.rec.totals()
	latency, service = new(Histogram), new(Histogram)
	latency.Merge(&t.latency)
	service.Merge(&t.service)
	return latency, service
}
