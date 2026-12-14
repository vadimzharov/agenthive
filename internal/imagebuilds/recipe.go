package imagebuilds

import (
	"fmt"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

const MaxDockerfileBytes = 64 * 1024

const (
	BaseToolboxBuiltin = "builtin"
	BaseToolboxCatalog = "catalog"
	BaseToolboxImage   = "image"
)

type BaseToolbox struct {
	Source         string `json:"source"`
	CatalogEntry   string `json:"catalogEntry,omitempty"`
	Image          string `json:"image,omitempty"`
	PullCredential string `json:"pullCredential,omitempty"`
}

type Recipe struct {
	Name         string      `json:"name"`
	Description  string      `json:"description"`
	Repository   string      `json:"repository"`
	Dockerfile   string      `json:"dockerfile"`
	BaseToolbox  BaseToolbox `json:"baseToolbox"`
	BuiltIn      bool        `json:"builtIn,omitempty"`
	Edited       bool        `json:"edited,omitempty"`
	DefinitionID string      `json:"definitionID,omitempty"` // agent definition this recipe builds for (e.g. "claude")
}

var repositorySegmentPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)

func ValidateRecipe(recipe Recipe) error {
	if problems := validation.IsDNS1123Label(recipe.Name); len(problems) > 0 {
		return fmt.Errorf("name must be a DNS-1123 label: %s", strings.Join(problems, ", "))
	}
	if len(recipe.Dockerfile) == 0 {
		return fmt.Errorf("dockerfile must not be empty")
	}
	if len(recipe.Dockerfile) > MaxDockerfileBytes {
		return fmt.Errorf("dockerfile must be at most %d bytes", MaxDockerfileBytes)
	}
	if !repositorySegmentPattern.MatchString(recipe.Repository) {
		return fmt.Errorf("repository must be one lowercase repository path segment")
	}
	return ValidateBaseToolbox(recipe.BaseToolbox)
}

func ValidateBaseToolbox(base BaseToolbox) error {
	switch base.Source {
	case "":
		if base.CatalogEntry != "" || base.Image != "" || base.PullCredential != "" {
			return fmt.Errorf("baseToolbox fields require a source")
		}
	case BaseToolboxBuiltin:
		if base.CatalogEntry != "" || base.Image != "" || base.PullCredential != "" {
			return fmt.Errorf("builtin baseToolbox must not include catalogEntry, image, or pullCredential")
		}
	case BaseToolboxCatalog:
		if strings.TrimSpace(base.CatalogEntry) == "" || base.Image != "" || base.PullCredential != "" {
			return fmt.Errorf("catalog baseToolbox requires catalogEntry and must not include image or pullCredential")
		}
	case BaseToolboxImage:
		if strings.TrimSpace(base.Image) == "" || base.CatalogEntry != "" {
			return fmt.Errorf("image baseToolbox requires image and must not include catalogEntry")
		}
	default:
		return fmt.Errorf("baseToolbox.source must be builtin, catalog, or image")
	}
	return nil
}
