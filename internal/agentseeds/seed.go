// Package agentseeds embeds and reconciles the built-in agent definitions.
package agentseeds

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	"github.com/vadimzharov/agenthive/internal/platformenv"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"
)

const installHashAnnotation = "agenthive.io/seeded-install-hash"

//go:embed seeds/*.yaml
var seedFiles embed.FS

type Seed struct{ ID, YAML string }

func Seeds() []Seed {
	entries, err := seedFiles.ReadDir("seeds")
	if err != nil {
		return nil
	}
	seeds := make([]Seed, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".yaml" {
			continue
		}
		data, err := seedFiles.ReadFile(path.Join("seeds", entry.Name()))
		if err == nil {
			seeds = append(seeds, Seed{ID: strings.TrimSuffix(entry.Name(), ".yaml"), YAML: string(data)})
		}
	}
	priority := map[string]int{"opencode": 0, "claude": 1, "codex": 2}
	sort.Slice(seeds, func(i, j int) bool {
		pi, iok := priority[seeds[i].ID]
		pj, jok := priority[seeds[j].ID]
		if iok != jok {
			return iok
		}
		if iok {
			return pi < pj
		}
		return seeds[i].ID < seeds[j].ID
	})
	return seeds
}
func IsSeed(name string) bool {
	for _, s := range Seeds() {
		if s.ID == name {
			return true
		}
	}
	return false
}

// ComputeStatus derives the admin-facing status of a built-in definition from
// its current spec, the recorded seed baseline, and the canonical seed.
func ComputeStatus(live, canonicalSeed *v1alpha1.AgentDefinition) (edited, pinned, newer bool) {
	if live == nil || canonicalSeed == nil || !IsSeed(live.Name) {
		return false, false, false
	}
	if baseline := live.Annotations[crdseed.SeededSpecHashAnnotation]; baseline != "" {
		if current, err := SpecHash(live.Spec); err == nil {
			edited = current != baseline
		}
	}
	if baseline := live.Annotations[installHashAnnotation]; baseline != "" {
		if current, err := installHash(live.Spec.Install); err == nil {
			pinned = current != baseline
		}
	}
	seedSpecHash, seedErr := SpecHash(canonicalSeed.Spec)
	liveSpecHash, liveErr := SpecHash(live.Spec)
	baseline := live.Annotations[crdseed.SeededSpecHashAnnotation]
	newer = seedErr == nil && liveErr == nil && liveSpecHash != seedSpecHash && (live.Status.NewerBuiltInAvailable || (baseline != "" && baseline != seedSpecHash) || live.Status.SeededHash != hashSeed(canonicalSeed))
	return edited, pinned, newer
}

func hashSeed(seed *v1alpha1.AgentDefinition) string {
	for _, s := range Seeds() {
		if s.ID == seed.Name {
			return hash(s.YAML)
		}
	}
	return ""
}

func CanonicalSeed(name string) (*v1alpha1.AgentDefinition, bool) {
	for _, seed := range Seeds() {
		if seed.ID == name {
			var d v1alpha1.AgentDefinition
			if yaml.Unmarshal([]byte(seed.YAML), &d) != nil {
				return nil, false
			}
			return &d, true
		}
	}
	return nil, false
}

func SeedDefinitions(ctx context.Context, c client.Client, namespace string) error {
	for _, seed := range Seeds() {
		if err := seedOne(ctx, c, namespace, seed); err != nil {
			return fmt.Errorf("seeding agent definition %s: %w", seed.ID, err)
		}
	}
	return nil
}

func seedOne(ctx context.Context, c client.Client, namespace string, seed Seed) error {
	var desired v1alpha1.AgentDefinition
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		return err
	}
	desired.Namespace = namespace
	key := types.NamespacedName{Namespace: namespace, Name: seed.ID}
	var live v1alpha1.AgentDefinition
	err := c.Get(ctx, key, &live)
	pinned := false
	if err == nil {
		if previous := live.Annotations[installHashAnnotation]; previous != "" {
			_, pinned, _ = ComputeStatus(&live, &desired)
			if pinned {
				preserveInstallPin(&desired.Spec.Install, live.Spec.Install)
			}
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}

	if err := crdseed.SeedOne(ctx, c, &desired, hash(seed.YAML), crdseed.Accessors[*v1alpha1.AgentDefinition]{
		SpecHash:                   func(d *v1alpha1.AgentDefinition) (string, error) { return SpecHash(d.Spec) },
		SpecWriteHash:              func(d *v1alpha1.AgentDefinition) (string, error) { return FullSpecHash(d.Spec) },
		NewerOnSeedDrift:           true,
		SpecValue:                  func(d *v1alpha1.AgentDefinition) any { return d.Spec },
		SetSpec:                    func(d, src *v1alpha1.AgentDefinition) { d.Spec = src.Spec },
		SeedHash:                   func(d *v1alpha1.AgentDefinition) string { return d.Status.SeededHash },
		SetSeedHash:                func(d *v1alpha1.AgentDefinition, v string) { d.Status.SeededHash = v },
		Newer:                      func(d *v1alpha1.AgentDefinition) bool { return d.Status.NewerBuiltInAvailable },
		SetNewer:                   func(d *v1alpha1.AgentDefinition, v bool) { d.Status.NewerBuiltInAvailable = v },
		IncrementBuiltInGeneration: func(d *v1alpha1.AgentDefinition) { d.Status.BuiltInGeneration++ },
	}); err != nil {
		return err
	}
	if err := c.Get(ctx, key, &live); err != nil {
		return err
	}
	if live.Annotations == nil {
		live.Annotations = map[string]string{}
	}
	var canonical v1alpha1.AgentDefinition
	if err := yaml.Unmarshal([]byte(seed.YAML), &canonical); err != nil {
		return err
	}
	canonicalInstallHash, _ := installHash(canonical.Spec.Install)
	annotationChanged := live.Annotations[installHashAnnotation] != canonicalInstallHash
	live.Annotations[installHashAnnotation] = canonicalInstallHash
	if annotationChanged {
		if err := c.Update(ctx, &live); err != nil {
			return err
		}
		if err := c.Get(ctx, key, &live); err != nil {
			return err
		}
	}
	edited, _, newer := ComputeStatus(&live, &canonical)
	if live.Status.Edited != edited || live.Status.VersionPinnedByAdmin != pinned || live.Status.NewerBuiltInAvailable != newer {
		live.Status.Edited = edited
		live.Status.VersionPinnedByAdmin = pinned
		live.Status.NewerBuiltInAvailable = newer
		return c.Status().Update(ctx, &live)
	}
	return nil
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func SpecHash(spec v1alpha1.AgentDefinitionSpec) (string, error) {
	copy := spec
	copy.Install = v1alpha1.AgentInstallSpec{Image: "", NPM: nil, BaseImage: spec.Install.BaseImage}
	if spec.Install.NPM != nil {
		n := *spec.Install.NPM
		n.Version = ""
		n.Integrity = ""
		copy.Install.NPM = &n
	}
	b, err := json.Marshal(copy)
	if err != nil {
		return "", err
	}
	return hash(string(b)), nil
}

func FullSpecHash(spec v1alpha1.AgentDefinitionSpec) (string, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	return hash(string(b)), nil
}
func installHash(install v1alpha1.AgentInstallSpec) (string, error) {
	b, e := json.Marshal(install)
	if e != nil {
		return "", e
	}
	return hash(string(b)), nil
}
func preserveInstallPin(dst *v1alpha1.AgentInstallSpec, live v1alpha1.AgentInstallSpec) {
	if live.Image != "" {
		dst.Image = live.Image
	}
	if live.NPM != nil && dst.NPM != nil {
		dst.NPM.Version = live.NPM.Version
		dst.NPM.Integrity = live.NPM.Integrity
	}
}

type Validator struct{ client.Client }

func (v *Validator) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	var d v1alpha1.AgentDefinition
	if err := v.Get(ctx, req.NamespacedName, &d); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	c := ValidateDefinition(&d)
	c.ObservedGeneration = d.Generation
	conditionChanged := true
	if old := apiMeta.FindStatusCondition(d.Status.Conditions, "Valid"); old != nil && old.Status == c.Status && old.Reason == c.Reason && old.Message == c.Message && old.ObservedGeneration == c.ObservedGeneration {
		conditionChanged = false
	}
	canonical, isBuiltIn := CanonicalSeed(d.Name)
	edited, pinned, newer := ComputeStatus(&d, canonical)
	statusChanged := isBuiltIn && (d.Status.Edited != edited || d.Status.VersionPinnedByAdmin != pinned || d.Status.NewerBuiltInAvailable != newer)
	if !conditionChanged && !statusChanged {
		return reconcile.Result{}, nil
	}
	if conditionChanged {
		apiMeta.SetStatusCondition(&d.Status.Conditions, c)
	}
	if isBuiltIn {
		d.Status.Edited = edited
		d.Status.VersionPinnedByAdmin = pinned
		d.Status.NewerBuiltInAvailable = newer
	}
	return reconcile.Result{}, v.Status().Update(ctx, &d)
}
func SetupValidator(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&v1alpha1.AgentDefinition{}, builder.WithPredicates(predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return true }, UpdateFunc: func(e event.UpdateEvent) bool { return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() }, DeleteFunc: func(event.DeleteEvent) bool { return false }, GenericFunc: func(event.GenericEvent) bool { return false },
	})).Complete(&Validator{Client: mgr.GetClient()})
}

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func ValidateDefinition(d *v1alpha1.AgentDefinition) metav1.Condition {
	msg := "Agent definition is valid"
	reason := "Valid"
	state := metav1.ConditionTrue
	if errs := validateSpec(d.Spec); len(errs) > 0 {
		state = metav1.ConditionFalse
		reason = "SchemaInvalid"
		msg = strings.Join(errs, "; ")
	}
	return metav1.Condition{Type: "Valid", Status: state, Reason: reason, Message: msg}
}
func validateSpec(s v1alpha1.AgentDefinitionSpec) []string {
	var errs []string
	if len(s.Install.ExtraPath) > 10 {
		errs = append(errs, "spec.install.extraPath must contain at most 10 entries")
	}
	seenExtraPath := map[string]bool{}
	for i, entry := range s.Install.ExtraPath {
		field := fmt.Sprintf("spec.install.extraPath[%d]", i)
		badSegment := false
		for _, segment := range strings.Split(entry, "/") {
			if segment == ".." {
				badSegment = true
			}
		}
		if len(entry) > 256 || !strings.HasPrefix(entry, "/") || strings.ContainsAny(entry, ":\\$` \t\r\n") || badSegment {
			errs = append(errs, field+" must be an absolute path (up to 256 characters) without colons, whitespace, expansions, or '..' segments")
		}
		if seenExtraPath[entry] {
			errs = append(errs, field+" duplicates an earlier entry")
		}
		seenExtraPath[entry] = true
	}
	for _, env := range append(append([]v1alpha1.AgentEnvSpec{}, s.Env...), func() []v1alpha1.AgentEnvSpec {
		if s.LLM != nil {
			return s.LLM.Env
		}
		return nil
	}()...) {
		if platformenv.IsManaged(env.Name) {
			errs = append(errs, fmt.Sprintf("environment variable %q is managed by AgentHive", env.Name))
		}
	}
	if strings.TrimSpace(s.DisplayName) == "" {
		errs = append(errs, "displayName is required")
	}
	if strings.TrimSpace(s.Summary) == "" {
		errs = append(errs, "summary is required")
	}
	if !utf8.ValidString(s.Icon) || len(s.Icon) > 8*1024 {
		errs = append(errs, "icon must be valid UTF-8 and at most 8 KiB")
	}
	if s.Icon != "" && !strings.HasPrefix(strings.TrimSpace(s.Icon), "<svg") {
		errs = append(errs, "icon must be an SVG")
	}
	if strings.Contains(strings.ToLower(s.Icon), "<script") || strings.Contains(strings.ToLower(s.Icon), "foreignobject") || regexp.MustCompile(`(?i)\son[a-z]+\s*=|(?:href|src)\s*=\s*["']https?://`).MatchString(s.Icon) {
		errs = append(errs, "icon contains unsafe SVG content")
	}
	imageInstall := s.Install.Image != ""
	npmInstall := s.Install.NPM != nil && s.Install.BaseImage != ""
	if imageInstall == npmInstall {
		errs = append(errs, "install must specify exactly one of image or npm with baseImage")
	}
	if s.Install.NPM != nil {
		n := s.Install.NPM
		if n.Version == "" || strings.ContainsAny(n.Version, "*^~<> ") || strings.EqualFold(n.Version, "latest") {
			errs = append(errs, "install.npm.version must be an exact version")
		}
		if !strings.HasPrefix(n.Integrity, "sha512-") {
			errs = append(errs, "install.npm.integrity must be a sha512 SRI string")
		} else if _, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(n.Integrity, "sha512-")); err != nil || len(strings.TrimPrefix(n.Integrity, "sha512-")) != 88 {
			errs = append(errs, "install.npm.integrity must contain a valid sha512 digest")
		}
	}
	for label, p := range map[string]string{"user.home": s.User.Home, "paths.config": s.Paths.Config, "paths.data": s.Paths.Data, "paths.uploads": s.Paths.Uploads} {
		if !path.IsAbs(p) || path.Clean(p) != p || p == "/" || strings.Contains(p, "\\") {
			errs = append(errs, label+" must be a normalized absolute path")
		}
	}
	if s.Paths.Skills != "" && (!path.IsAbs(s.Paths.Skills) || path.Clean(s.Paths.Skills) != s.Paths.Skills) {
		errs = append(errs, "paths.skills must be a normalized absolute path")
	}
	if s.Paths.SkillsMount != "" && s.Paths.SkillsMount != "folder" && s.Paths.SkillsMount != "files" {
		errs = append(errs, "paths.skillsMount must be folder or files")
	}
	for _, p := range []string{s.Paths.Config, s.Paths.Data, s.Paths.Uploads, s.Paths.Skills} {
		if p != "" && strings.HasPrefix(p, "/proc/") {
			errs = append(errs, "agent paths must not be under /proc")
		}
	}
	for _, m := range s.Modes {
		if m != "persistent" && m != "task" {
			errs = append(errs, "modes must contain only persistent or task")
			break
		}
	}
	if len(s.Modes) == 0 {
		errs = append(errs, "at least one mode is required")
	}
	if s.Adapter != "" && s.Adapter != "opencode" && s.Adapter != "claude" {
		errs = append(errs, "unknown adapter "+s.Adapter)
	}
	if s.Adapter == "opencode" && s.Task != nil && s.Task.Output != "" && s.Task.Output != "adapter" {
		errs = append(errs, "opencode adapter task output must be adapter")
	}
	parseTemplate := func(label, value string) {
		funcs := template.FuncMap{"quote": func(v any) string { return fmt.Sprint(v) }, "default": func(a, b any) any {
			if b == nil {
				return a
			}
			if value, ok := b.(string); ok && value == "" {
				return a
			}
			return b
		}, "toJson": func(v any) string { b, _ := json.Marshal(v); return string(b) }, "toYaml": func(v any) string { b, _ := yaml.Marshal(v); return string(b) }, "lower": strings.ToLower, "upper": strings.ToUpper, "trunc": func(n int, v string) string {
			if n < 0 || len(v) <= n {
				return v
			}
			return v[:n]
		}}
		if _, err := template.New(label).Funcs(funcs).Parse(value); err != nil {
			errs = append(errs, label+" template: "+err.Error())
		}
	}
	filePaths := make(map[string]struct{}, len(s.Files))
	staticFileBytes := 0
	for i, f := range s.Files {
		if !path.IsAbs(f.Path) || path.Clean(f.Path) != f.Path {
			errs = append(errs, "file paths must be normalized absolute paths")
		}
		if strings.ContainsAny(f.Path, "\t\r\n") {
			errs = append(errs, fmt.Sprintf("files[%d].path must not contain tabs or newlines", i))
		}
		if strings.HasPrefix(f.Path, "/etc/agenthive/") || f.Path == "/etc/agenthive" {
			errs = append(errs, fmt.Sprintf("files[%d].path must not be under /etc/agenthive", i))
		}
		if _, exists := filePaths[f.Path]; exists {
			errs = append(errs, fmt.Sprintf("duplicate file path: %s", f.Path))
		}
		filePaths[f.Path] = struct{}{}
		if !f.FromAdapter {
			staticFileBytes += len(f.Content)
		}
		if f.Mode != "overlay" && f.Mode != "seed" && f.Mode != "replace" {
			errs = append(errs, "file mode must be overlay, seed, or replace")
		}
		if (f.Content == "") == !f.FromAdapter {
			errs = append(errs, "each file needs exactly one of content or fromAdapter")
		}
		if f.FromAdapter && s.Adapter == "" {
			errs = append(errs, "files.fromAdapter requires an adapter")
		}
		parseTemplate(fmt.Sprintf("files[%d].content", i), f.Content)
	}
	if staticFileBytes > 900*1024 {
		errs = append(errs, "static file content total must not exceed 900 KiB")
	}
	for _, e := range append(append([]v1alpha1.AgentEnvSpec{}, s.Env...), func() []v1alpha1.AgentEnvSpec {
		if s.LLM != nil {
			return s.LLM.Env
		}
		return nil
	}()...) {
		parseTemplate("env.value", e.Value)
	}
	if s.Task != nil {
		for _, a := range s.Task.Command {
			parseTemplate("task.command", a)
		}
		if s.Task.Session != nil {
			for _, args := range []*v1alpha1.AgentTaskArgsSpec{s.Task.Session.StartArgs, s.Task.Session.ResumeArgs} {
				if args != nil {
					for _, a := range args.Args {
						parseTemplate("task args", a)
					}
				}
			}
		}
	}
	if s.Interactive != nil {
		if s.Interactive.Terminal != nil {
			for _, a := range s.Interactive.Terminal.Command {
				parseTemplate("interactive.terminal.command", a)
			}
		}
		if s.Interactive.Web != nil {
			for _, a := range s.Interactive.Web.Command {
				parseTemplate("interactive.web.command", a)
			}
			if s.Interactive.Web.Terminal != nil {
				for _, a := range s.Interactive.Web.Terminal.Command {
					parseTemplate("interactive.web.terminal.command", a)
				}
			}
		}
	}
	if s.Task != nil {
		if len(s.Task.Command) == 0 {
			errs = append(errs, "task.command is required")
		}
		if s.Task.Output != "" && s.Task.Output != "text" && s.Task.Output != "adapter" {
			errs = append(errs, "task.output must be text or adapter")
		}
		if ss := s.Task.Session; ss != nil {
			n := 0
			if ss.Generate != "" {
				n++
			}
			if ss.FromOutput != "" {
				n++
				r, e := regexp.Compile(ss.FromOutput)
				if e != nil || len(r.SubexpNames()) != 2 {
					errs = append(errs, "task.session.fromOutput must compile and contain exactly one capture group")
				}
			}
			if ss.FromAdapter {
				n++
				if s.Adapter == "" {
					errs = append(errs, "task.session.fromAdapter requires an adapter")
				}
			}
			if n != 1 {
				errs = append(errs, "task.session must specify exactly one capture method")
			}
			for _, a := range []*v1alpha1.AgentTaskArgsSpec{ss.StartArgs, ss.ResumeArgs} {
				if a != nil && a.Position != "" && a.Position != "end" && a.Position != "afterFirst" {
					errs = append(errs, "task args position must be end or afterFirst")
				}
			}
		}
	}
	return errs
}

// ValidateSessionID checks the stable task-session id contract shared by adapters.
func ValidateSessionID(id string) bool { return sessionIDPattern.MatchString(id) }
