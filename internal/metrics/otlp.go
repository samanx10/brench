package metrics

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// OTLP/HTTP JSON encoding of the metrics data model
// (opentelemetry-proto ExportMetricsServiceRequest, JSON mapping): 64-bit
// integers are strings, enums are numbers, field names are lowerCamelCase.
// Counters are cumulative monotonic sums, histograms are explicit-bucket
// histograms with cumulative temporality, everything else is a gauge.

type otlpRequest struct {
	ResourceMetrics []otlpResourceMetrics `json:"resourceMetrics"`
}

type otlpResourceMetrics struct {
	Resource     otlpResource       `json:"resource"`
	ScopeMetrics []otlpScopeMetrics `json:"scopeMetrics"`
}

type otlpResource struct {
	Attributes []otlpKV `json:"attributes"`
}

type otlpScopeMetrics struct {
	Scope   otlpScope    `json:"scope"`
	Metrics []otlpMetric `json:"metrics"`
}

type otlpScope struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

type otlpKV struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

type otlpValue struct {
	StringValue string `json:"stringValue"`
}

type otlpMetric struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Unit        string         `json:"unit,omitempty"`
	Gauge       *otlpGauge     `json:"gauge,omitempty"`
	Sum         *otlpSum       `json:"sum,omitempty"`
	Histogram   *otlpHistogram `json:"histogram,omitempty"`
}

type otlpGauge struct {
	DataPoints []otlpNumberPoint `json:"dataPoints"`
}

// Aggregation temporality: 2 = AGGREGATION_TEMPORALITY_CUMULATIVE.
const otlpCumulative = 2

type otlpSum struct {
	DataPoints             []otlpNumberPoint `json:"dataPoints"`
	AggregationTemporality int               `json:"aggregationTemporality"`
	IsMonotonic            bool              `json:"isMonotonic"`
}

type otlpHistogram struct {
	DataPoints             []otlpHistPoint `json:"dataPoints"`
	AggregationTemporality int             `json:"aggregationTemporality"`
}

type otlpNumberPoint struct {
	Attributes        []otlpKV `json:"attributes,omitempty"`
	StartTimeUnixNano string   `json:"startTimeUnixNano,omitempty"`
	TimeUnixNano      string   `json:"timeUnixNano"`
	AsInt             *string  `json:"asInt,omitempty"`
	AsDouble          *float64 `json:"asDouble,omitempty"`
}

type otlpHistPoint struct {
	Attributes        []otlpKV  `json:"attributes,omitempty"`
	StartTimeUnixNano string    `json:"startTimeUnixNano"`
	TimeUnixNano      string    `json:"timeUnixNano"`
	Count             string    `json:"count"`
	Sum               float64   `json:"sum"`
	BucketCounts      []string  `json:"bucketCounts"`
	ExplicitBounds    []float64 `json:"explicitBounds"`
}

func nanos(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

func attrs(ls []Label) []otlpKV {
	if len(ls) == 0 {
		return nil
	}
	out := make([]otlpKV, len(ls))
	for i, l := range ls {
		out[i] = otlpKV{Key: l.Name, Value: otlpValue{StringValue: l.Value}}
	}
	return out
}

// EncodeOTLP encodes fams as an OTLP/HTTP JSON ExportMetricsServiceRequest.
// start is when the cumulative series began (the run start); now stamps
// every point. Sums are named without Prometheus' _total suffix (an OTLP to
// Prometheus bridge adds it back).
func EncodeOTLP(fams []Family, version string, start, now time.Time) ([]byte, error) {
	if start.IsZero() || start.After(now) {
		start = now
	}
	st, ts := nanos(start), nanos(now)
	var ms []otlpMetric
	for _, f := range fams {
		m := otlpMetric{Name: f.Name, Description: f.Help, Unit: f.Unit}
		switch f.Kind {
		case Counter:
			m.Name = strings.TrimSuffix(f.Name, "_total")
			sum := &otlpSum{AggregationTemporality: otlpCumulative, IsMonotonic: true}
			for _, p := range f.Points {
				v := strconv.FormatInt(int64(math.Round(p.Value)), 10)
				sum.DataPoints = append(sum.DataPoints, otlpNumberPoint{Attributes: attrs(p.Labels), StartTimeUnixNano: st, TimeUnixNano: ts, AsInt: &v})
			}
			m.Sum = sum
		case Gauge:
			g := &otlpGauge{}
			for _, p := range f.Points {
				v := p.Value
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue // JSON has no NaN or Inf
				}
				g.DataPoints = append(g.DataPoints, otlpNumberPoint{Attributes: attrs(p.Labels), TimeUnixNano: ts, AsDouble: &v})
			}
			m.Gauge = g
		case HistogramKind:
			h := &otlpHistogram{AggregationTemporality: otlpCumulative}
			for _, p := range f.Points {
				hp := p.Hist
				// OTLP buckets are per bucket, not cumulative, and there is
				// one more than there are bounds (the overflow bucket).
				counts := make([]string, len(hp.Bounds)+1)
				var prev int64
				for i, c := range hp.Counts {
					counts[i] = strconv.FormatInt(c-prev, 10)
					prev = c
				}
				counts[len(hp.Bounds)] = strconv.FormatInt(hp.Count-prev, 10)
				h.DataPoints = append(h.DataPoints, otlpHistPoint{
					Attributes: attrs(p.Labels), StartTimeUnixNano: st, TimeUnixNano: ts,
					Count: strconv.FormatInt(hp.Count, 10), Sum: hp.Sum, BucketCounts: counts, ExplicitBounds: hp.Bounds,
				})
			}
			m.Histogram = h
		}
		ms = append(ms, m)
	}
	req := otlpRequest{ResourceMetrics: []otlpResourceMetrics{{
		Resource: otlpResource{Attributes: []otlpKV{
			{Key: "service.name", Value: otlpValue{StringValue: "brench"}},
			{Key: "service.version", Value: otlpValue{StringValue: version}},
		}},
		ScopeMetrics: []otlpScopeMetrics{{Scope: otlpScope{Name: "github.com/samanx10/brench", Version: version}, Metrics: ms}},
	}}}
	return json.Marshal(req)
}

// EncodeInflux encodes fams as InfluxDB line protocol, one line per series,
// field "value", nanosecond timestamps. Histograms become name_bucket lines
// with an le tag (cumulative, like Prometheus) plus name_sum and name_count.
func EncodeInflux(fams []Family, now time.Time) []byte {
	var b strings.Builder
	ts := strconv.FormatInt(now.UnixNano(), 10)
	line := func(name string, ls []Label, extra *Label, value string) {
		b.WriteString(influxEscape(name, false))
		for _, l := range ls {
			if l.Value == "" {
				continue // line protocol has no empty tag values
			}
			b.WriteByte(',')
			b.WriteString(influxEscape(l.Name, true))
			b.WriteByte('=')
			b.WriteString(influxEscape(l.Value, true))
		}
		if extra != nil {
			b.WriteString("," + extra.Name + "=" + influxEscape(extra.Value, true))
		}
		b.WriteString(" value=")
		b.WriteString(value)
		b.WriteByte(' ')
		b.WriteString(ts)
		b.WriteByte('\n')
	}
	for _, f := range fams {
		for _, p := range f.Points {
			if p.Hist == nil {
				if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
					continue
				}
				if f.Kind == Counter {
					line(f.Name, p.Labels, nil, strconv.FormatInt(int64(math.Round(p.Value)), 10)+"i")
				} else {
					line(f.Name, p.Labels, nil, strconv.FormatFloat(p.Value, 'g', -1, 64))
				}
				continue
			}
			h := p.Hist
			for i, bd := range h.Bounds {
				line(f.Name+"_bucket", p.Labels, &Label{"le", fmtFloat(bd)}, strconv.FormatInt(h.Counts[i], 10)+"i")
			}
			line(f.Name+"_bucket", p.Labels, &Label{"le", "+Inf"}, strconv.FormatInt(h.Count, 10)+"i")
			line(f.Name+"_sum", p.Labels, nil, strconv.FormatFloat(h.Sum, 'g', -1, 64))
			line(f.Name+"_count", p.Labels, nil, strconv.FormatInt(h.Count, 10)+"i")
		}
	}
	return []byte(b.String())
}

// influxEscape escapes a measurement name (commas, spaces) or a tag key or
// value (commas, equals signs, spaces).
func influxEscape(s string, tag bool) string {
	r := strings.NewReplacer(`\`, `\\`, ",", `\,`, " ", `\ `, "\n", `\n`)
	if tag {
		r = strings.NewReplacer(`\`, `\\`, ",", `\,`, " ", `\ `, "=", `\=`, "\n", `\n`)
	}
	return r.Replace(s)
}
