package commands

import "testing"

func TestNewModulesAreRegistered(t *testing.T) {
	r := NewRegistry()
	RegisterAll(r)

	want := []string{
		// Campo minado
		"minado", "mina", "minatips", "mineshelp", "minareset",
		// Akinator
		"akinator", "resetaki",
		// Gartic
		"gartic", "garticrank",
		// Proteções
		"antiimg", "antiaudio", "antivideo", "antidoc", "antisticker",
		"anticontato", "anticatalogo", "antiloc", "antilinkgp", "antilinkhard",
		"protecoes",
		// Cavalos
		"cavalos", "lojadecavalos", "comprarcavalo", "estabulo", "meucavalo",
		"treinarcavalo", "alimentarcavalo", "vendercavalo", "corridacavalo",
		// Galos
		"galos", "lojadegalos", "comprargalo", "galinheiro", "meugalo",
		"treinargalo", "alimentargalo", "vendergalo", "competirgalo",
		// IA
		"fotoia", "fotoia2", "deepseek", "iaprov",
	}
	for _, name := range want {
		if r.Get(name) == nil {
			t.Fatalf("comando %q não registrado", name)
		}
	}
}

func TestNoDuplicateCommandNames(t *testing.T) {
	r := NewRegistry()
	RegisterAll(r)
	seen := make(map[string]int)
	for _, c := range r.AllUnique() {
		seen[c.Name]++
		if seen[c.Name] > 1 {
			t.Fatalf("comando duplicado: %s", c.Name)
		}
	}
}
