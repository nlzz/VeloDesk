package signaling

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Release é uma versão do agente publicada: o velodesk-agent.json, ao lado do executável.
// O servidor só a repassa. Quem confere a assinatura é o agente, porque o servidor pode ser invadido.
type Release struct {
	Version   string   `json:"version"`
	SHA256    string   `json:"sha256"`
	Signature string   `json:"signature"`
	Only      []string `json:"only,omitempty"` // IDs que a recebem; só vale na pasta de teste
}

// SignedText é o que a assinatura cobre. O agente refaz o mesmo texto.
func (r Release) SignedText() []byte {
	return []byte("velodesk-agent\n" + r.Version + "\n" + r.SHA256)
}

// ManifestPath devolve o .json que acompanha o executável.
func ManifestPath(binary string) string {
	return strings.TrimSuffix(binary, filepath.Ext(binary)) + ".json"
}

// ReleaseFor devolve a versão publicada para o terminal e o caminho do executável, ou nil se não há nenhuma.
// shortcut: lê o arquivo a cada batida; guardar em memória quando houver centenas de terminais.
func (h *Hub) ReleaseFor(agentID string) (*Release, string) {
	folder, name := filepath.Split(h.config.AgentBinary)
	trial := filepath.Join(folder, "teste", name)
	if release := readRelease(trial); release != nil && slices.Contains(release.Only, agentID) {
		return release, trial
	}
	return readRelease(h.config.AgentBinary), h.config.AgentBinary
}

func readRelease(binary string) *Release {
	raw, err := os.ReadFile(ManifestPath(binary))
	if err != nil {
		return nil // nada publicado
	}
	var release Release
	if err := json.Unmarshal(raw, &release); err != nil || release.Version == "" || cleanVersion(release.Version) == "" {
		log.Printf("[Signaling] Publicação ilegível em %s: %v", ManifestPath(binary), err)
		return nil
	}
	if _, err := os.Stat(binary); err != nil {
		log.Printf("[Signaling] Publicação sem o executável: %v", err)
		return nil
	}
	return &release
}

// offerUpdate avisa o terminal de que há outra versão. Aceitar ou não é com ele.
func (h *Hub) offerUpdate(c *Client) {
	if c.Role != RoleAgent {
		return
	}
	release, _ := h.ReleaseFor(c.ID)
	if release == nil || release.Version == c.Device.AgentVersion {
		return
	}
	c.SendJSON(UpdateAvailableMessage{
		Type:      TypeUpdateAvailable,
		Version:   release.Version,
		SHA256:    release.SHA256,
		Signature: release.Signature,
	})
}
