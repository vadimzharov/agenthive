package instances

import (
	"bytes"
	"encoding/json"
)

// Issue #5 renamed the LiteLLM-specific instance fields to generic LLM
// gateway ones (litellmBaseUrl -> llmBaseUrl, litellmModels -> llmModels,
// litellmSetDefault -> llmSetDefault). The UnmarshalJSON methods below
// keep accepting the old names, so store records written before the
// rename (re-saved under the new names on their next write) and API
// clients still sending the old fields keep working. A new-name field
// that is set always wins over its legacy twin.

type legacyLLMFields struct {
	BaseURL    string   `json:"litellmBaseUrl"`
	Models     []string `json:"litellmModels"`
	SetDefault *bool    `json:"litellmSetDefault"`
}

func decodeLegacyLLMFields(data []byte) (legacyLLMFields, error) {
	var l legacyLLMFields
	err := json.Unmarshal(data, &l)
	return l, err
}

func (s *StoredSpec) UnmarshalJSON(data []byte) error {
	type plain StoredSpec
	if err := json.Unmarshal(data, (*plain)(s)); err != nil {
		return err
	}
	l, err := decodeLegacyLLMFields(data)
	if err != nil {
		return err
	}
	if s.LLMBaseURL == "" && l.BaseURL != "" {
		s.LLMBaseURL = l.BaseURL
	}
	if s.LLMModels == nil && l.Models != nil {
		s.LLMModels = l.Models
	}
	if !s.LLMSetDefault && l.SetDefault != nil {
		s.LLMSetDefault = *l.SetDefault
	}
	return nil
}

func (r *CreateRequest) UnmarshalJSON(data []byte) error {
	type plain CreateRequest
	aux := struct {
		*plain
		legacyLLMFields
	}{plain: (*plain)(r)}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	if r.LLMBaseURL == "" && aux.legacyLLMFields.BaseURL != "" {
		r.LLMBaseURL = aux.legacyLLMFields.BaseURL
	}
	if r.LLMModels == nil && aux.legacyLLMFields.Models != nil {
		r.LLMModels = aux.legacyLLMFields.Models
	}
	if r.LLMSetDefault == nil && aux.legacyLLMFields.SetDefault != nil {
		r.LLMSetDefault = aux.legacyLLMFields.SetDefault
	}
	return nil
}

func (r *UpdateRequest) UnmarshalJSON(data []byte) error {
	type plain UpdateRequest
	aux := struct {
		*plain
		legacyLLMFields
	}{plain: (*plain)(r)}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	if r.LLMBaseURL == "" && aux.legacyLLMFields.BaseURL != "" {
		r.LLMBaseURL = aux.legacyLLMFields.BaseURL
	}
	if r.LLMModels == nil && aux.legacyLLMFields.Models != nil {
		r.LLMModels = aux.legacyLLMFields.Models
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	_, r.resourceRequestsCPUPresent = fields["resourceRequestsCpu"]
	_, r.resourceRequestsMemoryPresent = fields["resourceRequestsMemory"]
	_, r.resourceLimitsCPUPresent = fields["resourceLimitsCpu"]
	_, r.resourceLimitsMemoryPresent = fields["resourceLimitsMemory"]
	return nil
}
