package importer

import (
	"testing"
)

// TestObjectParameterStyles: an object parameter is written in its style
// (it was JSON: deep={"min":5,"max":9}).
func TestObjectParameterStyles(t *testing.T) {
	spec := []byte(`openapi: 3.0.3
servers: [{url: https://x.example.com}]
paths:
  /a/{pt}:
    get:
      parameters:
        - {name: pt, in: path, required: true, schema: {type: object, example: {r: 1, g: 2}}}
        - {name: deep, in: query, required: true, style: deepObject, schema: {type: object, properties: {min: {type: number, example: 5}, max: {type: number, example: 9}}}}
        - {name: form, in: query, required: true, example: {lat: 1.5, lng: 2}, schema: {type: object}}
        - {name: csv, in: query, required: true, explode: false, schema: {type: object, example: {a: x y, b: z}}}
        - {name: X-Obj, in: header, required: true, explode: true, schema: {type: object, example: {k: v, n: 3}}}
        - {name: pref, in: cookie, required: true, schema: {type: object, example: {theme: dark}}}
        - {name: js, in: query, required: true, content: {application/json: {example: {q: 1}}}}
        - {name: opt, in: query, schema: {type: object, example: {skip: me}}}
`)
	cfg, _, skipped, err := ImportOpenAPI(spec, OpenAPIOptions{})
	if err != nil || len(skipped) != 0 {
		t.Fatal(err, skipped)
	}
	st := cfg.Scenario.Steps[0]
	want := "https://x.example.com/a/r,1,g,2?deep%5Bmin%5D=5&deep%5Bmax%5D=9&lat=1.5&lng=2&csv=a,x+y,b,z&js=%7B%22q%22%3A1%7D"
	if st.URL != want {
		t.Fatalf("url\n got %s\nwant %s", st.URL, want)
	}
	if st.Headers["X-Obj"] != "k=v,n=3" || st.Headers["Cookie"] != "pref=theme,dark" {
		t.Fatalf("headers %v", st.Headers)
	}
}

// TestArrayParameterDelimiters: a non-exploded array is one parameter with
// the style's delimiter written as it is (tags=small,friendly, not
// small%2Cfriendly), and each value escaped.
func TestArrayParameterDelimiters(t *testing.T) {
	spec := []byte(`openapi: 3.1.0
servers: [{url: https://x.example.com}]
paths:
  /a/{ids}:
    get:
      parameters:
        - {name: ids, in: path, required: true, schema: {type: array, items: {type: integer}}, example: [3, 4]}
        - {name: tags, in: query, required: true, explode: false, schema: {type: array, items: {type: string}}, example: [small, "a,b c"]}
        - {name: pipes, in: query, required: true, style: pipeDelimited, explode: false, schema: {type: array, items: {type: string}}, example: [x, y]}
        - {name: spaces, in: query, required: true, style: spaceDelimited, explode: false, schema: {type: array, items: {type: string}}, example: [x, y]}
        - {name: many, in: query, required: true, schema: {type: array, items: {type: string}}, example: [p, q]}
`)
	cfg, _, skipped, err := ImportOpenAPI(spec, OpenAPIOptions{})
	if err != nil || len(skipped) != 0 {
		t.Fatal(err, skipped)
	}
	want := "https://x.example.com/a/3,4?tags=small,a%2Cb+c&pipes=x|y&spaces=x%20y&many=p&many=q"
	if got := cfg.Scenario.Steps[0].URL; got != want {
		t.Fatalf("url\n got %s\nwant %s", got, want)
	}
}

// TestSwaggerCollectionFormats: Swagger 2.0 collectionFormat maps to the
// OpenAPI 3 styles.
func TestSwaggerCollectionFormats(t *testing.T) {
	spec := []byte(`swagger: "2.0"
host: x.example.com
schemes: [https]
paths:
  /a:
    get:
      parameters:
        - {name: c, in: query, required: true, type: array, items: {type: string}, x-example: [a, b]}
        - {name: s, in: query, required: true, type: array, collectionFormat: ssv, items: {type: string}, x-example: [a, b]}
        - {name: p, in: query, required: true, type: array, collectionFormat: pipes, items: {type: string}, x-example: [a, b]}
        - {name: m, in: query, required: true, type: array, collectionFormat: multi, items: {type: string}, x-example: [a, b]}
      responses: {"200": {description: ok}}
`)
	cfg, _, skipped, err := ImportOpenAPI(spec, OpenAPIOptions{})
	if err != nil || len(skipped) != 0 {
		t.Fatal(err, skipped)
	}
	want := "https://x.example.com/a?c=a,b&s=a%20b&p=a|b&m=a&m=b"
	if got := cfg.Scenario.Steps[0].URL; got != want {
		t.Fatalf("url\n got %s\nwant %s", got, want)
	}
}
