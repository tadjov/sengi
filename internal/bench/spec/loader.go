package spec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/tadjov/sengi/internal/bench/origin"
	"github.com/tadjov/sengi/internal/bench/version"
	"gopkg.in/yaml.v3"
)

// expandConnectionEnvVars substitutes ${VAR} / $VAR references in every
// engine's connection string. This keeps secrets out of spec.yaml — authors
// write connection: "${PG_DSN}" and the value is pulled from the environment
// at load time, so it never appears in committed YAML or in report provenance.
func expandConnectionEnvVars(bs *BenchSpec) {
	for name, eng := range bs.Engines {
		eng.Connection = os.ExpandEnv(eng.Connection)
		bs.Engines[name] = eng
	}
}

// LoadFromFile reads, parses, and validates a spec YAML. Relative paths in
// jobs[].suite are rewritten to be absolute and rooted at the spec file's
// directory — so downstream loaders work regardless of process CWD.
//
// This is the only place that does the path rewrite; runner/cmd_pool/
// cmd_validate consume the resolved spec and never need to know where the
// spec was loaded from.
func LoadFromFile(path string) (*BenchSpec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read spec file: %w", err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("abs spec path: %w", err)
	}
	bs, err := Parse(data)
	if err != nil {
		return nil, err
	}
	resolveJobSuitePaths(bs, filepath.Dir(abs))
	if groups := bs.Metrics.DuplicateGroups; groups != "" && !filepath.IsAbs(groups) {
		bs.Metrics.DuplicateGroups = filepath.Join(filepath.Dir(abs), groups)
	}
	expandConnectionEnvVars(bs)
	return bs, nil
}

// resolveJobSuitePaths rewrites every job's relative Suite path to absolute,
// anchored at the spec file's directory. Absolute paths are left alone.
func resolveJobSuitePaths(bs *BenchSpec, specDir string) {
	for i := range bs.Jobs {
		s := bs.Jobs[i].Suite
		if s == "" || filepath.IsAbs(s) {
			continue
		}
		bs.Jobs[i].Suite = filepath.Join(specDir, s)
	}
}

func Parse(data []byte) (*BenchSpec, error) {
	var s BenchSpec
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse spec YAML: %w", err)
	}
	if err := validate(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

func validate(s *BenchSpec) error {
	if err := version.CheckSchema(s.SchemaVersion, "spec"); err != nil {
		return err
	}
	if s.ID == "" {
		return fmt.Errorf("spec is missing required field: id")
	}
	if !s.Kind.Valid() {
		return fmt.Errorf("spec has invalid kind %q (want one of: fts, structured, fuzzy, semantic, hybrid)", s.Kind)
	}
	if s.Kind == "" {
		s.Warnings = append(s.Warnings,
			"spec has no kind — set one of fts|structured|fuzzy|semantic|hybrid to enable paradigm preconditions")
	}
	if len(s.Jobs) == 0 {
		return fmt.Errorf("spec has no jobs")
	}
	if len(s.Engines) == 0 {
		return fmt.Errorf("spec has no engines")
	}
	for i, j := range s.Jobs {
		if j.Name == "" {
			return fmt.Errorf("job at index %d has no name", i)
		}
		if j.Suite == "" {
			return fmt.Errorf("job %q has no suite", j.Name)
		}
		if len(j.Engines) == 0 {
			return fmt.Errorf("job %q has no engines", j.Name)
		}
		if j.Origin != "" {
			if _, err := origin.Parse(string(j.Origin)); err != nil {
				return fmt.Errorf("job %q: %w", j.Name, err)
			}
		}
		for _, engRef := range j.Engines {
			if _, ok := s.Engines[engRef]; !ok {
				return fmt.Errorf("job %q references unknown engine %q", j.Name, engRef)
			}
		}
	}
	for name, eng := range s.Engines {
		if eng.Type == "" {
			return fmt.Errorf("engine %q has no type", name)
		}
		if !eng.Type.Valid() {
			return fmt.Errorf("engine %q has invalid type %q", name, eng.Type)
		}
		if eng.Type == EngineFusion {
			if err := validateFusion(s, name, eng); err != nil {
				return err
			}
			continue
		}
		if eng.Fusion != nil {
			return fmt.Errorf("engine %q of type %s declares fusion, which only a fusion engine takes", name, eng.Type)
		}
		if eng.Connection == "" {
			return fmt.Errorf("engine %q has no connection", name)
		}
		if err := validateQueriesFrom(s, name, eng); err != nil {
			return err
		}
	}
	if err := validateDefaults(s); err != nil {
		return err
	}
	if s.Judging.ContentRunes < 0 {
		return fmt.Errorf("judging.content_runes %d is negative", s.Judging.ContentRunes)
	}
	if len(s.Metrics.KValues) == 0 {
		s.Metrics.KValues = []int{3, 5, 10}
	}
	if err := CheckKValues(s.Metrics.KValues, s.Defaults.PoolDepth); err != nil {
		return fmt.Errorf("metrics.k_values: %w", err)
	}
	if s.Metrics.RelevanceThreshold <= 0 {
		s.Metrics.RelevanceThreshold = 1
	}
	if s.Runs.Warmup <= 0 {
		s.Runs.Warmup = 1
	}
	if s.Runs.Iterations <= 0 {
		s.Runs.Iterations = 3
	}
	if s.Runs.QueryTimeout < 0 {
		return fmt.Errorf("runs.query_timeout %s is negative", s.Runs.QueryTimeout)
	}
	if s.Runs.QueryTimeout == 0 {
		s.Runs.QueryTimeout = DefaultQueryTimeout
	}
	return validateComparisons(s)
}

// validateComparisons checks each side names a declared job and one of that
// job's engines, and that a comparison holds two different cells.
func validateComparisons(s *BenchSpec) error {
	for i, c := range s.Comparisons {
		if err := checkJobEngine(s, c.A); err != nil {
			return fmt.Errorf("comparison %d: a: %w", i, err)
		}
		if err := checkJobEngine(s, c.B); err != nil {
			return fmt.Errorf("comparison %d: b: %w", i, err)
		}
		if c.A == c.B {
			return fmt.Errorf("comparison %d compares %s with itself", i, c.A)
		}
	}
	return nil
}

func checkJobEngine(s *BenchSpec, cell JobEngine) error {
	if cell == (JobEngine{}) {
		return errors.New("missing")
	}
	job := slices.IndexFunc(s.Jobs, func(j Job) bool { return j.Name == cell.Job })
	if job < 0 {
		return fmt.Errorf("job %q is not a declared job", cell.Job)
	}
	if !slices.Contains(s.Jobs[job].Engines, cell.Engine) {
		return fmt.Errorf("%s: job %q does not run engine %q", cell, cell.Job, cell.Engine)
	}
	return nil
}

// validateQueriesFrom checks an engine alias points at a declared engine of its
// own type other than itself, and that the target is not an alias in turn.
// Aliasing is deliberately one level: resolution never walks a chain, so a
// chain declared here would silently resolve to the wrong query block.
func validateQueriesFrom(s *BenchSpec, name string, eng Engine) error {
	if eng.QueriesFrom == "" {
		return nil
	}
	if eng.QueriesFrom == name {
		return fmt.Errorf("engine %q has queries_from pointing at itself", name)
	}
	target, ok := s.Engines[eng.QueriesFrom]
	if !ok {
		return fmt.Errorf("engine %q has queries_from %q, which is not a declared engine", name, eng.QueriesFrom)
	}
	if target.QueriesFrom != "" {
		return fmt.Errorf("engine %q has queries_from %q, which is itself an alias of %q — queries_from does not chain",
			name, eng.QueriesFrom, target.QueriesFrom)
	}
	if target.Type != eng.Type {
		return fmt.Errorf("engine %q (type %s) has queries_from %q (type %s): an alias must reuse a block written for its own engine type",
			name, eng.Type, eng.QueriesFrom, target.Type)
	}
	return nil
}

// validateFusion checks a fusion engine names a method, a positive rank
// constant and window, and two or more declared legs that run queries
// themselves. It reads its legs' blocks, so it takes no connection, alias or
// params of its own.
func validateFusion(s *BenchSpec, name string, eng Engine) error {
	f := eng.Fusion
	if f == nil {
		return fmt.Errorf("engine %q of type fusion has no fusion block", name)
	}
	if eng.Connection != "" || eng.QueriesFrom != "" || len(eng.Params) > 0 || len(eng.ConnectionSettings) > 0 {
		return fmt.Errorf("engine %q of type fusion takes only a fusion block: its legs connect and hold the queries", name)
	}
	if _, err := ParseFusionMethod(string(f.Method)); err != nil {
		return fmt.Errorf("engine %q: %w", name, err)
	}
	if f.RankConstant <= 0 {
		return fmt.Errorf("engine %q: fusion rank_constant %d must be positive", name, f.RankConstant)
	}
	if f.Window <= 0 {
		return fmt.Errorf("engine %q: fusion window %d must be positive", name, f.Window)
	}
	if len(f.Legs) < 2 {
		return fmt.Errorf("engine %q: fusion needs two or more legs, got %v", name, f.Legs)
	}
	for i, leg := range f.Legs {
		target, ok := s.Engines[leg]
		if !ok {
			return fmt.Errorf("engine %q: fusion leg %q is not a declared engine", name, leg)
		}
		if target.Type == EngineFusion {
			return fmt.Errorf("engine %q: fusion leg %q is itself a fusion engine", name, leg)
		}
		if slices.Contains(f.Legs[:i], leg) {
			return fmt.Errorf("engine %q: fusion leg %q is listed twice", name, leg)
		}
	}
	return nil
}

// KnownStrategies is set at startup by the cmd layer (which has the registry).
// Keeping spec free of a hard dep on judgment avoids an upstream import cycle
// risk if judgment ever needs spec types. Nil means "skip validation".
var KnownStrategies func() []string

// validateDefaults checks defaults.judgments shape:
//   - empty → ok (CLI must supply --judgments)
//   - path-like (contains "/" or ends in .yaml/.yml) → trusted, validated at load
//   - bare name → must be a known strategy
func validateDefaults(s *BenchSpec) error {
	v := s.Defaults.Judgments
	if v == "" {
		return nil
	}
	if looksLikeJudgmentsPath(v) {
		return nil
	}
	if KnownStrategies == nil {
		return nil // CLI didn't wire the registry; defer to runtime
	}
	for _, k := range KnownStrategies() {
		if k == v {
			return nil
		}
	}
	return fmt.Errorf("spec.defaults.judgments=%q is not a known strategy and not a path (expected one of: %v, or a path to an annotations YAML)",
		v, KnownStrategies())
}

func looksLikeJudgmentsPath(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r == '/' || r == filepath.Separator {
			return true
		}
	}
	ext := filepath.Ext(s)
	return ext == ".yaml" || ext == ".yml"
}
