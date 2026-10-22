package xolo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

func TestListModelsReadsDeclarations(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"acme/gpt","name":"gpt","description":" Rédaction et synthèse ","context_length":128000,
			 "architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},
			 "supported_parameters":["temperature","tools","tool_choice"],
			 "pricing":{"prompt":0.00015,"completion":0.0006},
			 "xolo":{"capabilities_declared":true,"currency":"EUR"}},
			{"id":"acme/assistant","name":"assistant",
			 "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
			 "supported_parameters":["temperature"],"pricing":{"prompt":0,"completion":0},
			 "xolo":{"capabilities_declared":false}},
			{"id":"acme/older","name":"older","context_length":8000,
			 "architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},
			 "supported_parameters":["reasoning"],"pricing":{"prompt":0.001,"completion":0.002}}
		]}`))
	}))
	defer server.Close()

	models, err := New(server.URL, testToken, server.Client(), time.Second).ListModels(context.Background(), domain.GatewayAccess{})
	if err != nil {
		t.Fatalf("ListModels() error = %v", err)
	}
	if len(models) != 3 {
		t.Fatalf("ListModels() = %+v", models)
	}

	declared := models[0]
	if declared.Description != "Rédaction et synthèse" || declared.ContextLength != 128_000 {
		t.Errorf("declared model = %+v", declared)
	}
	if declared.Capabilities == nil || *declared.Capabilities != (domain.ModelCapabilities{Vision: true, Tools: true}) {
		t.Errorf("declared capabilities = %+v", declared.Capabilities)
	}
	if declared.Price == nil || *declared.Price != (domain.ModelPrice{Prompt: 0.00015, Completion: 0.0006, Currency: "EUR"}) {
		t.Errorf("declared price = %+v", declared.Price)
	}

	for _, undeclared := range models[1:] {
		if undeclared.Capabilities != nil || undeclared.Price != nil {
			t.Errorf("%s: capabilities %+v, price %+v, want neither", undeclared.ID, undeclared.Capabilities, undeclared.Price)
		}
	}
	if models[2].ContextLength != 8_000 {
		t.Errorf("an older gateway keeps its context length, got %d", models[2].ContextLength)
	}
}

func TestListModelsMarksTheOtherNamesOfAModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"acme/default","name":"default"},
			{"id":"acme/team/default","name":"default"},
			{"id":"~/default","name":"default"},
			{"id":"acme/team/small","name":"small"}
		]}`))
	}))
	defer server.Close()

	models, err := New(server.URL, testToken, server.Client(), time.Second).ListModels(context.Background(), domain.GatewayAccess{})
	if err != nil {
		t.Fatalf("ListModels() error = %v", err)
	}
	var ids, aliases []string
	for _, model := range models {
		ids = append(ids, model.ID)
		if model.Alias {
			aliases = append(aliases, model.ID)
		}
	}
	if want := []string{"acme/default", "acme/team/default", "~/default", "acme/team/small"}; !slices.Equal(ids, want) {
		t.Errorf("ListModels() IDs = %v, want %v", ids, want)
	}
	if want := []string{"acme/team/default"}; !slices.Equal(aliases, want) {
		t.Errorf("aliases = %v, want %v", aliases, want)
	}
}

func TestListModelsDropsPricesThatAreNotPrices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"acme/negative","name":"negative","pricing":{"prompt":-0.001,"completion":0.002},"xolo":{"currency":"EUR"}},
			{"id":"acme/huge","name":"huge","pricing":{"prompt":0.001,"completion":1e300},"xolo":{"currency":"EUR"}},
			{"id":"acme/bounded","name":"bounded","pricing":{"prompt":0,"completion":1000000},"xolo":{"currency":"EUR"}}
		]}`))
	}))
	defer server.Close()

	models, err := New(server.URL, testToken, server.Client(), time.Second).ListModels(context.Background(), domain.GatewayAccess{})
	if err != nil || len(models) != 3 {
		t.Fatalf("ListModels() = %+v, %v", models, err)
	}
	if models[0].Price != nil || models[1].Price != nil {
		t.Errorf("invalid prices kept: %+v, %+v", models[0].Price, models[1].Price)
	}
	if models[2].Price == nil || models[2].Price.Completion != 1_000_000 {
		t.Errorf("bounded price = %+v", models[2].Price)
	}
}
