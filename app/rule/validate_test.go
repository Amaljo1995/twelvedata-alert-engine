package rule

import "testing"

func TestValidateCreateJSONSymbolsMustBeArray(t *testing.T) {
	err := validateCreateJSON([]byte(`{"name":"x","symbols":"BTC/USD","condition":{"left":{"price":{}},"op":"gt","right":{"value":0}}}`))
	if err == nil || err.Error() != "symbols: expected array" {
		t.Fatalf("got %v", err)
	}
}

func TestValidateCreateJSONNameType(t *testing.T) {
	err := validateCreateJSON([]byte(`{"name":1,"symbols":["BTC/USD"],"condition":{"left":{"price":{}},"op":"gt","right":{"value":0}}}`))
	if err == nil || err.Error() != "name: expected string" {
		t.Fatalf("got %v", err)
	}
}

func TestValidateCreateJSONOK(t *testing.T) {
	err := validateCreateJSON([]byte(`{"name":"x","symbols":["BTC/USD"],"condition":{"left":{"price":{}},"op":"gt","right":{"value":0}}}`))
	if err != nil {
		t.Fatal(err)
	}
}
