module github.com/medivhc/fwdstack

go 1.22

require medivhc/tracekit v0.1.0

require gopkg.in/yaml.v3 v3.0.1

// tracekit's module path (medivhc/tracekit) has no dot in its first element, so
// the go command cannot fetch it directly. The code is published at
// github.com/medivhc/tracekit; map the declared path onto the tagged release.
replace medivhc/tracekit => github.com/medivhc/tracekit v0.1.0
