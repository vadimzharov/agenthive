package instances

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const customSkillLabel = "agenthive.io/custom-skill"
const customSkillDataKey = "skill.json"

var customSkillNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var ErrCustomSkillNotFound = fmt.Errorf("custom skill not found")
var ErrCustomSkillAlreadyExists = fmt.Errorf("custom skill already exists")

type CustomSkill struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Body        string    `json:"body"`
	ContentHash string    `json:"contentHash"`
	CreatedAt   time.Time `json:"createdAt"`
	// UpdatedBy is the actor who last created/modified this skill (issue #223).
	UpdatedBy string `json:"updatedBy,omitempty"`
	// UpdatedAt is when the skill was last created/modified (issue #223).
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
	SkillHiveDisplay
}

// SkillHiveDisplay opts a custom skill into the Hive view (issue #121):
// every agent the skill is attached to draws an extra hex labeled
// HiveLabel. Display-only -- it's deliberately not part of ContentHash,
// so toggling it or editing the label never marks attached instances'
// copies as outdated or needs a Helm upgrade. Skills saved before #121
// decode with the zero value (off, no label).
type SkillHiveDisplay struct {
	ShowOnHive bool   `json:"showOnHive"`
	HiveLabel  string `json:"hiveLabel"`
}

// validate applies the same limit as the capability hex labels
// (maxHexLabelLen, see SetHarnessCapabilityLabels) so a skill label
// can't overflow its hex either, and requires a label when the skill is
// shown -- a blank skill hex would be indistinguishable from an empty
// ring position.
func (d SkillHiveDisplay) validate() error {
	if strings.TrimSpace(d.HiveLabel) != d.HiveLabel {
		return fmt.Errorf("hiveLabel must not start or end with whitespace")
	}
	if d.ShowOnHive && d.HiveLabel == "" {
		return fmt.Errorf("hiveLabel is required when showOnHive is true")
	}
	if len(d.HiveLabel) > maxHexLabelLen {
		return fmt.Errorf("hiveLabel: %q is longer than %d characters", d.HiveLabel, maxHexLabelLen)
	}
	for _, r := range d.HiveLabel {
		if unicode.IsControl(r) {
			return fmt.Errorf("hiveLabel must not contain control characters")
		}
	}
	return nil
}

type CustomSkillManager struct {
	k8s       kubernetes.Interface
	namespace string
}

func NewCustomSkillManager(clientset kubernetes.Interface, namespace string) *CustomSkillManager {
	return &CustomSkillManager{k8s: clientset, namespace: namespace}
}

func customSkillObjectName(name string) string { return "agenthive-skill-" + name }

func validateCustomSkillName(name string) error {
	if len(name) > 57 || !customSkillNameRE.MatchString(name) {
		return fmt.Errorf("name must match %q and be at most 57 characters", customSkillNameRE.String())
	}
	return nil
}

func validateCustomSkill(name, description, body string) error {
	if len(name) > 57 || !customSkillNameRE.MatchString(name) {
		return fmt.Errorf("name must match %q and be at most 57 characters", customSkillNameRE.String())
	}
	if isBuiltinSkillName(name) {
		return fmt.Errorf("name %q collides with a built-in skill", name)
	}
	if description == "" {
		return fmt.Errorf("description is required")
	}
	if strings.ContainsAny(description, "\r\n") {
		return fmt.Errorf("description must be a single line")
	}
	for _, r := range description {
		if unicode.IsControl(r) && r != '\t' {
			return fmt.Errorf("description must not contain control characters")
		}
	}
	if len(description) > 1024 {
		return fmt.Errorf("description must be at most 1024 characters")
	}
	if len(body) > 65536 {
		return fmt.Errorf("body must be at most 65536 bytes")
	}
	return nil
}

func BuildSkillMarkdown(name, description, body string) string {
	description = strings.ReplaceAll(description, "\\", "\\\\")
	description = strings.ReplaceAll(description, "\"", "\\\"")
	description = strings.ReplaceAll(description, "\r", "\\r")
	description = strings.ReplaceAll(description, "\n", "\\n")
	return "---\nname: " + name + "\ndescription: \"" + description + "\"\n---\n\n" + body
}

func ComputeContentHash(name, description, body string) string {
	sum := sha256.Sum256([]byte(BuildSkillMarkdown(name, description, body)))
	return hex.EncodeToString(sum[:])
}

func (m *CustomSkillManager) Create(ctx context.Context, name, description, body string, hive SkillHiveDisplay) (*CustomSkill, error) {
	if err := validateCustomSkill(name, description, body); err != nil {
		return nil, err
	}
	if err := hive.validate(); err != nil {
		return nil, err
	}
	skill := &CustomSkill{Name: name, Description: description, Body: body, ContentHash: ComputeContentHash(name, description, body), CreatedAt: time.Now(), SkillHiveDisplay: hive}
	if a := ActorFrom(ctx); a != "" {
		skill.UpdatedBy = a
		skill.UpdatedAt = time.Now().UTC()
	}
	if err := m.save(ctx, skill, true); err != nil {
		return nil, err
	}
	return skill, nil
}

func (m *CustomSkillManager) Get(ctx context.Context, name string) (*CustomSkill, error) {
	if err := validateCustomSkillName(name); err != nil {
		return nil, err
	}
	cm, err := m.k8s.CoreV1().ConfigMaps(m.namespace).Get(ctx, customSkillObjectName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrCustomSkillNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading custom skill: %w", err)
	}
	return decodeCustomSkill(cm)
}

func (m *CustomSkillManager) List(ctx context.Context) ([]*CustomSkill, error) {
	list, err := m.k8s.CoreV1().ConfigMaps(m.namespace).List(ctx, metav1.ListOptions{LabelSelector: customSkillLabel + "=true"})
	if err != nil {
		return nil, fmt.Errorf("listing custom skills: %w", err)
	}
	skills := make([]*CustomSkill, 0, len(list.Items))
	for i := range list.Items {
		skill, err := decodeCustomSkill(&list.Items[i])
		if err != nil {
			log.Printf("warning: skipping corrupt custom skill ConfigMap %q: %v", list.Items[i].Name, err)
			continue
		}
		skills = append(skills, skill)
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills, nil
}

// Update is a full replace, the Hive display fields included: omitting
// showOnHive/hiveLabel from a PUT turns the hex off.
func (m *CustomSkillManager) Update(ctx context.Context, name, description, body string, hive SkillHiveDisplay) (*CustomSkill, error) {
	if err := validateCustomSkill(name, description, body); err != nil {
		return nil, err
	}
	if err := hive.validate(); err != nil {
		return nil, err
	}
	existing, err := m.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	skill := &CustomSkill{Name: name, Description: description, Body: body, ContentHash: ComputeContentHash(name, description, body), CreatedAt: existing.CreatedAt, SkillHiveDisplay: hive}
	if a := ActorFrom(ctx); a != "" {
		skill.UpdatedBy = a
		skill.UpdatedAt = time.Now().UTC()
	}
	if err := m.save(ctx, skill, false); err != nil {
		return nil, err
	}
	return skill, nil
}

func (m *CustomSkillManager) Delete(ctx context.Context, name string) error {
	if err := validateCustomSkillName(name); err != nil {
		return err
	}
	err := m.k8s.CoreV1().ConfigMaps(m.namespace).Delete(ctx, customSkillObjectName(name), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return ErrCustomSkillNotFound
	}
	if err != nil {
		return fmt.Errorf("deleting custom skill: %w", err)
	}
	return nil
}

func (m *CustomSkillManager) save(ctx context.Context, skill *CustomSkill, create bool) error {
	raw, err := json.Marshal(skill)
	if err != nil {
		return fmt.Errorf("encoding custom skill: %w", err)
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: customSkillObjectName(skill.Name), Namespace: m.namespace, Labels: map[string]string{customSkillLabel: "true"}}, Data: map[string]string{customSkillDataKey: string(raw)}}
	if create {
		_, err = m.k8s.CoreV1().ConfigMaps(m.namespace).Create(ctx, cm, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return ErrCustomSkillAlreadyExists
		}
	} else {
		cm, err = m.k8s.CoreV1().ConfigMaps(m.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return ErrCustomSkillNotFound
		}
		if err == nil {
			cm.Labels = map[string]string{customSkillLabel: "true"}
			cm.Data = map[string]string{customSkillDataKey: string(raw)}
			_, err = m.k8s.CoreV1().ConfigMaps(m.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		}
	}
	if err != nil {
		return fmt.Errorf("writing custom skill: %w", err)
	}
	return nil
}

func decodeCustomSkill(cm *corev1.ConfigMap) (*CustomSkill, error) {
	if cm.Labels == nil || cm.Labels[customSkillLabel] != "true" {
		return nil, fmt.Errorf("custom skill ConfigMap %q missing label %q", cm.Name, customSkillLabel)
	}
	raw, ok := cm.Data[customSkillDataKey]
	if !ok {
		return nil, fmt.Errorf("custom skill ConfigMap %q is missing %q", cm.Name, customSkillDataKey)
	}
	var skill CustomSkill
	if err := json.Unmarshal([]byte(raw), &skill); err != nil {
		return nil, fmt.Errorf("decoding custom skill ConfigMap %q: %w", cm.Name, err)
	}
	return &skill, nil
}

// Built-in skills that aren't capability toggles: buildValues enables
// each one when its agent type has a managed, read-only config file
// (issue #67). See charts/agenthive-instance/values.yaml's skills map.
const (
	opencodeConfigSkill = "opencode-config"
	codexConfigSkill    = "codex-config"
	agentFilesSkill     = "agent-files"
	uploadsSkill        = "uploads"
)

// isBuiltinSkillName reports whether a custom skill would collide with a
// skill AgentHive ships itself -- same mount directory, same ConfigMap.
func isBuiltinSkillName(name string) bool {
	if name == opencodeConfigSkill || name == codexConfigSkill || name == agentFilesSkill || name == uploadsSkill {
		return true
	}
	for _, cap := range capabilityRegistry {
		if cap.Name() == name {
			return true
		}
	}
	return false
}
