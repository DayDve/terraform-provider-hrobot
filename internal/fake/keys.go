package fake

import (
	"cmp"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

type key struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Size        int    `json:"size"`
	Data        string `json:"data"`
	CreatedAt   string `json:"created_at"`
}

// keys serves /key.
type keys struct {
	mu            sync.Mutex
	byFingerprint map[string]key
}

func registerKeys(mux *http.ServeMux) {
	k := &keys{byFingerprint: map[string]key{}}
	mux.HandleFunc("GET /key", k.list)
	mux.HandleFunc("POST /key", k.create)
	mux.HandleFunc("GET /key/{fingerprint}", k.get)
	mux.HandleFunc("POST /key/{fingerprint}", k.rename)
	mux.HandleFunc("DELETE /key/{fingerprint}", k.delete)
}

func (k *keys) list(w http.ResponseWriter, _ *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.byFingerprint) == 0 {
		api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "No keys found")
		return
	}
	all := slices.SortedFunc(maps.Values(k.byFingerprint), func(a, b key) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Fingerprint, b.Fingerprint))
	})
	out := make([]map[string]*key, len(all))
	for i := range all {
		out[i] = wrap(&all[i])
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (k *keys) create(w http.ResponseWriter, r *http.Request) {
	pub, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(r.PostFormValue("data")))
	if err != nil || strings.TrimSpace(string(rest)) != "" {
		writeInvalid(w, "data")
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	fp := ssh.FingerprintLegacyMD5(pub)
	if _, ok := k.byFingerprint[fp]; ok {
		api.WriteError(w, http.StatusConflict, "KEY_ALREADY_EXISTS", "The key already exists")
		return
	}
	typ, size := describe(pub)
	created := key{
		Name:        r.PostFormValue("name"),
		Fingerprint: fp,
		Type:        typ,
		Size:        size,
		Data:        strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))),
		CreatedAt:   time.Now().UTC().Format(time.DateTime),
	}
	k.byFingerprint[fp] = created
	api.WriteJSON(w, http.StatusCreated, wrap(&created))
}

func (k *keys) get(w http.ResponseWriter, r *http.Request) {
	k.serveKey(w, r, func(*key) {})
}

func (k *keys) rename(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	k.serveKey(w, r, func(v *key) { v.Name = name })
}

// serveKey applies change to the key of the request and responds with the result.
func (k *keys) serveKey(w http.ResponseWriter, r *http.Request, change func(*key)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	fp := r.PathValue("fingerprint")
	v, ok := k.byFingerprint[fp]
	if !ok {
		writeKeyNotFound(w)
		return
	}
	change(&v)
	k.byFingerprint[fp] = v
	api.WriteJSON(w, http.StatusOK, wrap(&v))
}

func (k *keys) delete(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	fp := r.PathValue("fingerprint")
	if _, ok := k.byFingerprint[fp]; !ok {
		writeKeyNotFound(w)
		return
	}
	delete(k.byFingerprint, fp)
}

func writeKeyNotFound(w http.ResponseWriter) {
	api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Key not found")
}

// writeInvalid reports an input parameter with an invalid value.
func writeInvalid(w http.ResponseWriter, field string) {
	api.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
		"status":  http.StatusBadRequest,
		"code":    "INVALID_INPUT",
		"message": "Invalid input parameters",
		"missing": nil,
		"invalid": []string{field},
	}})
}

// describe returns the key type and size as Robot reports them.
func describe(pub ssh.PublicKey) (typ string, size int) {
	crypto, ok := pub.(ssh.CryptoPublicKey)
	if !ok {
		return pub.Type(), 0
	}
	switch k := crypto.CryptoPublicKey().(type) {
	case *rsa.PublicKey:
		return "RSA", k.N.BitLen()
	case *ecdsa.PublicKey:
		return "ECDSA", k.Params().BitSize
	case ed25519.PublicKey:
		return "ED25519", 256
	default:
		return pub.Type(), 0
	}
}

// wrap puts a key into its Robot envelope.
func wrap(v *key) map[string]*key {
	return map[string]*key{"key": v}
}
