// Package charts embeds the agenthive-instance Helm chart into the
// AgentHive binary, so the control plane ships as a single artifact
// (binary + static web/ assets) with no separate chart volume/ConfigMap to
// keep in sync at deploy time. See internal/helmutil, which loads this
// chart via a temp-dir write-out + loader.LoadDir (Helm's chart loader
// wants a real filesystem path, not an fs.FS).
//
// charts/agenthive -- the chart that deploys AgentHive *itself* -- is
// deliberately NOT embedded here: nothing at runtime needs it, it's only
// ever consumed by `helm install` from this repo checkout or CI.
package charts

import "embed"

//go:embed all:agenthive-instance
var AgentHiveInstanceFS embed.FS
