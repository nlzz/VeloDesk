package signaling

import (
	"os"
	"path/filepath"
	"testing"
)

// publish grava um par de arquivos como os que vão para a VPS; conteúdo vazio não cria o arquivo.
func publish(t *testing.T, folder, manifest, binary string) {
	t.Helper()
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"velodesk-agent.json": manifest, "velodesk-agent.exe": binary} {
		path := filepath.Join(folder, name)
		if content == "" {
			_ = os.Remove(path)
		} else if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUpdateIsOfferedOnlyWhenThereIsAnotherVersion(t *testing.T) {
	st := newSessionTest(t)
	folder := t.TempDir()
	st.hub.config.AgentBinary = filepath.Join(folder, "velodesk-agent.exe")
	const good = `{"version":"1.1.1","sha256":"ab","signature":"cd"}`

	// ping devolve a oferta que acompanha a resposta, ou vazio.
	ping := func() UpdateAvailableMessage {
		st.send(st.agent, HeartbeatMessage{Type: TypePing})
		if pong := next[HeartbeatMessage](st, st.agent); pong.Type != TypePong {
			t.Fatalf("o ping ficou sem resposta: %+v", pong)
		}
		if len(st.agent.Send) == 0 {
			return UpdateAvailableMessage{}
		}
		return next[UpdateAvailableMessage](st, st.agent)
	}
	for name, files := range map[string][2]string{
		"nada publicado":    {"", ""},
		"sem o executável":  {good, ""},
		"sem o .json":       {"", "MZ"},
		".json quebrado":    {`{"version":`, "MZ"},
		"versão sem número": {`{"version":"nova"}`, "MZ"},
	} {
		publish(t, folder, files[0], files[1])
		if offer := ping(); offer.Type != "" {
			t.Errorf("%s: ofereceu %+v", name, offer)
		}
	}

	publish(t, folder, good, "MZ")
	want := UpdateAvailableMessage{Type: TypeUpdateAvailable, Version: "1.1.1", SHA256: "ab", Signature: "cd"}
	if offer := ping(); offer != want {
		t.Errorf("esperava %+v, veio %+v", want, offer)
	}
	st.send(st.agent, RegisterMessage{Type: TypeRegister, Version: "1.1.0"})
	next[RegisterAckMessage](st, st.agent)
	if offer := next[UpdateAvailableMessage](st, st.agent); offer != want {
		t.Errorf("ao registrar: esperava %+v, veio %+v", want, offer)
	}
	st.send(st.agent, RegisterMessage{Type: TypeRegister, Version: "1.1.1"})
	next[RegisterAckMessage](st, st.agent)
	st.nothingFor(st.agent, "já tem a versão publicada")

	// O painel também manda ping, mas não se atualiza por aqui.
	panel := st.client(Identity{User: st.admin})
	st.send(panel, HeartbeatMessage{Type: TypePing})
	next[HeartbeatMessage](st, panel)
	st.nothingFor(panel, "oferta a um painel")
}

func TestATestVersionReachesOnlyTheListedComputers(t *testing.T) {
	st := newSessionTest(t)
	folder := t.TempDir()
	st.hub.config.AgentBinary = filepath.Join(folder, "velodesk-agent.exe")
	// Liberar é mover o par: a lista que sobra no arquivo principal não restringe ninguém.
	publish(t, folder, `{"version":"1.1.1","only":["999-999-999"]}`, "principal")
	publish(t, filepath.Join(folder, "teste"), `{"version":"1.1.2","only":["123-456-789"]}`, "teste")

	for id, want := range map[string]string{st.device.AgentID: "teste", "111-222-333": "principal"} {
		release, path := st.hub.ReleaseFor(id)
		if release == nil {
			t.Fatalf("%s ficou sem versão", id)
		}
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%s recebeu o executável %q; esperava %q", id, got, want)
		}
	}
}
