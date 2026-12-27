// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	egoscale "github.com/exoscale/egoscale/v3"
	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/platform/config/env"
	"github.com/go-acme/lego/v4/providers/dns/active24"
	"github.com/go-acme/lego/v4/providers/dns/alidns"
	"github.com/go-acme/lego/v4/providers/dns/aliesa"
	"github.com/go-acme/lego/v4/providers/dns/allinkl"
	"github.com/go-acme/lego/v4/providers/dns/alwaysdata"
	"github.com/go-acme/lego/v4/providers/dns/anexia"
	"github.com/go-acme/lego/v4/providers/dns/artfiles"
	"github.com/go-acme/lego/v4/providers/dns/arvancloud"
	"github.com/go-acme/lego/v4/providers/dns/auroradns"
	"github.com/go-acme/lego/v4/providers/dns/autodns"
	"github.com/go-acme/lego/v4/providers/dns/axelname"
	"github.com/go-acme/lego/v4/providers/dns/azion"
	"github.com/go-acme/lego/v4/providers/dns/azuredns"
	"github.com/go-acme/lego/v4/providers/dns/baiducloud"
	"github.com/go-acme/lego/v4/providers/dns/beget"
	"github.com/go-acme/lego/v4/providers/dns/binarylane"
	"github.com/go-acme/lego/v4/providers/dns/bindman"
	"github.com/go-acme/lego/v4/providers/dns/bluecat"
	"github.com/go-acme/lego/v4/providers/dns/bluecatv2"
	"github.com/go-acme/lego/v4/providers/dns/bookmyname"
	"github.com/go-acme/lego/v4/providers/dns/brandit"
	"github.com/go-acme/lego/v4/providers/dns/bunny"
	"github.com/go-acme/lego/v4/providers/dns/checkdomain"
	"github.com/go-acme/lego/v4/providers/dns/civo"
	"github.com/go-acme/lego/v4/providers/dns/clouddns"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/providers/dns/cloudns"
	"github.com/go-acme/lego/v4/providers/dns/cloudru"
	"github.com/go-acme/lego/v4/providers/dns/com35"
	"github.com/go-acme/lego/v4/providers/dns/conoha"
	"github.com/go-acme/lego/v4/providers/dns/conohav3"
	"github.com/go-acme/lego/v4/providers/dns/constellix"
	"github.com/go-acme/lego/v4/providers/dns/corenetworks"
	"github.com/go-acme/lego/v4/providers/dns/cpanel"
	"github.com/go-acme/lego/v4/providers/dns/czechia"
	"github.com/go-acme/lego/v4/providers/dns/ddnss"
	"github.com/go-acme/lego/v4/providers/dns/derak"
	"github.com/go-acme/lego/v4/providers/dns/desec"
	"github.com/go-acme/lego/v4/providers/dns/digitalocean"
	"github.com/go-acme/lego/v4/providers/dns/directadmin"
	"github.com/go-acme/lego/v4/providers/dns/dnsexit"
	"github.com/go-acme/lego/v4/providers/dns/dnshomede"
	"github.com/go-acme/lego/v4/providers/dns/dnsimple"
	"github.com/go-acme/lego/v4/providers/dns/dnsmadeeasy"
	"github.com/go-acme/lego/v4/providers/dns/dnspod"
	"github.com/go-acme/lego/v4/providers/dns/dode"
	"github.com/go-acme/lego/v4/providers/dns/domeneshop"
	"github.com/go-acme/lego/v4/providers/dns/dreamhost"
	"github.com/go-acme/lego/v4/providers/dns/duckdns"
	"github.com/go-acme/lego/v4/providers/dns/dyn"
	"github.com/go-acme/lego/v4/providers/dns/dyndnsfree"
	"github.com/go-acme/lego/v4/providers/dns/dynu"
	"github.com/go-acme/lego/v4/providers/dns/easydns"
	"github.com/go-acme/lego/v4/providers/dns/edgecenter"
	"github.com/go-acme/lego/v4/providers/dns/edgedns"
	"github.com/go-acme/lego/v4/providers/dns/edgeone"
	"github.com/go-acme/lego/v4/providers/dns/efficientip"
	"github.com/go-acme/lego/v4/providers/dns/epik"
	"github.com/go-acme/lego/v4/providers/dns/eurodns"
	"github.com/go-acme/lego/v4/providers/dns/excedo"
	"github.com/go-acme/lego/v4/providers/dns/exoscale"
	"github.com/go-acme/lego/v4/providers/dns/f5xc"
	"github.com/go-acme/lego/v4/providers/dns/freemyip"
	"github.com/go-acme/lego/v4/providers/dns/gandi"
	"github.com/go-acme/lego/v4/providers/dns/gandiv5"
	"github.com/go-acme/lego/v4/providers/dns/gcloud"
	"github.com/go-acme/lego/v4/providers/dns/gcore"
	"github.com/go-acme/lego/v4/providers/dns/gigahostno"
	"github.com/go-acme/lego/v4/providers/dns/glesys"
	"github.com/go-acme/lego/v4/providers/dns/godaddy"
	"github.com/go-acme/lego/v4/providers/dns/gravity"
	"github.com/go-acme/lego/v4/providers/dns/hetzner"
	"github.com/go-acme/lego/v4/providers/dns/hostingde"
	"github.com/go-acme/lego/v4/providers/dns/hostinger"
	"github.com/go-acme/lego/v4/providers/dns/hostingnl"
	"github.com/go-acme/lego/v4/providers/dns/hosttech"
	"github.com/go-acme/lego/v4/providers/dns/httpnet"
	"github.com/go-acme/lego/v4/providers/dns/httpreq"
	"github.com/go-acme/lego/v4/providers/dns/huaweicloud"
	"github.com/go-acme/lego/v4/providers/dns/hurricane"
	"github.com/go-acme/lego/v4/providers/dns/ibmcloud"
	"github.com/go-acme/lego/v4/providers/dns/iij"
	"github.com/go-acme/lego/v4/providers/dns/iijdpf"
	"github.com/go-acme/lego/v4/providers/dns/infoblox"
	"github.com/go-acme/lego/v4/providers/dns/infomaniak"
	"github.com/go-acme/lego/v4/providers/dns/internetbs" //nolint:misspell // upstream lego DNS provider for Internet.bs
	"github.com/go-acme/lego/v4/providers/dns/inwx"
	"github.com/go-acme/lego/v4/providers/dns/ionos"
	"github.com/go-acme/lego/v4/providers/dns/ionoscloud"
	"github.com/go-acme/lego/v4/providers/dns/ipv64"
	"github.com/go-acme/lego/v4/providers/dns/ispconfig"
	"github.com/go-acme/lego/v4/providers/dns/ispconfigddns"
	"github.com/go-acme/lego/v4/providers/dns/iwantmyname"
	"github.com/go-acme/lego/v4/providers/dns/jdcloud"
	"github.com/go-acme/lego/v4/providers/dns/joker"
	"github.com/go-acme/lego/v4/providers/dns/keyhelp"
	"github.com/go-acme/lego/v4/providers/dns/leaseweb"
	"github.com/go-acme/lego/v4/providers/dns/liara"
	"github.com/go-acme/lego/v4/providers/dns/limacity"
	"github.com/go-acme/lego/v4/providers/dns/linode"
	"github.com/go-acme/lego/v4/providers/dns/liquidweb"
	"github.com/go-acme/lego/v4/providers/dns/loopia"
	"github.com/go-acme/lego/v4/providers/dns/luadns"
	"github.com/go-acme/lego/v4/providers/dns/mailinabox"
	"github.com/go-acme/lego/v4/providers/dns/manageengine"
	"github.com/go-acme/lego/v4/providers/dns/metaname"
	"github.com/go-acme/lego/v4/providers/dns/metaregistrar"
	"github.com/go-acme/lego/v4/providers/dns/mijnhost"
	"github.com/go-acme/lego/v4/providers/dns/mittwald"
	"github.com/go-acme/lego/v4/providers/dns/myaddr"
	"github.com/go-acme/lego/v4/providers/dns/mydnsjp"
	"github.com/go-acme/lego/v4/providers/dns/mythicbeasts"
	"github.com/go-acme/lego/v4/providers/dns/namecheap"
	"github.com/go-acme/lego/v4/providers/dns/namedotcom"
	"github.com/go-acme/lego/v4/providers/dns/namesilo"
	"github.com/go-acme/lego/v4/providers/dns/namesurfer"
	"github.com/go-acme/lego/v4/providers/dns/nearlyfreespeech"
	"github.com/go-acme/lego/v4/providers/dns/neodigit"
	"github.com/go-acme/lego/v4/providers/dns/netcup"
	"github.com/go-acme/lego/v4/providers/dns/netlify"
	"github.com/go-acme/lego/v4/providers/dns/netnod"
	"github.com/go-acme/lego/v4/providers/dns/nicmanager"
	"github.com/go-acme/lego/v4/providers/dns/nicru"
	"github.com/go-acme/lego/v4/providers/dns/nifcloud"
	"github.com/go-acme/lego/v4/providers/dns/njalla"
	"github.com/go-acme/lego/v4/providers/dns/nodion"
	"github.com/go-acme/lego/v4/providers/dns/ns1"
	"github.com/go-acme/lego/v4/providers/dns/octenium"
	"github.com/go-acme/lego/v4/providers/dns/onecloudru"
	"github.com/go-acme/lego/v4/providers/dns/onlinenet"
	"github.com/go-acme/lego/v4/providers/dns/oraclecloud"
	"github.com/go-acme/lego/v4/providers/dns/otc"
	"github.com/go-acme/lego/v4/providers/dns/ovh"
	"github.com/go-acme/lego/v4/providers/dns/pdns"
	"github.com/go-acme/lego/v4/providers/dns/porkbun"
	"github.com/go-acme/lego/v4/providers/dns/rackspace"
	"github.com/go-acme/lego/v4/providers/dns/rainyun"
	"github.com/go-acme/lego/v4/providers/dns/rcodezero"
	"github.com/go-acme/lego/v4/providers/dns/regfish"
	"github.com/go-acme/lego/v4/providers/dns/regru"
	"github.com/go-acme/lego/v4/providers/dns/rfc2136"
	"github.com/go-acme/lego/v4/providers/dns/rimuhosting"
	"github.com/go-acme/lego/v4/providers/dns/route53"
	"github.com/go-acme/lego/v4/providers/dns/safedns"
	"github.com/go-acme/lego/v4/providers/dns/sakuracloud"
	"github.com/go-acme/lego/v4/providers/dns/scaleway"
	"github.com/go-acme/lego/v4/providers/dns/selectel"
	"github.com/go-acme/lego/v4/providers/dns/selectelv2"
	"github.com/go-acme/lego/v4/providers/dns/selfhostde"
	"github.com/go-acme/lego/v4/providers/dns/servercow"
	"github.com/go-acme/lego/v4/providers/dns/shellrent"
	"github.com/go-acme/lego/v4/providers/dns/simply"
	"github.com/go-acme/lego/v4/providers/dns/sonic"
	"github.com/go-acme/lego/v4/providers/dns/spaceship"
	"github.com/go-acme/lego/v4/providers/dns/stackpath"
	"github.com/go-acme/lego/v4/providers/dns/syse"
	"github.com/go-acme/lego/v4/providers/dns/technitium"
	"github.com/go-acme/lego/v4/providers/dns/tencentcloud"
	"github.com/go-acme/lego/v4/providers/dns/timewebcloud"
	"github.com/go-acme/lego/v4/providers/dns/todaynic"
	"github.com/go-acme/lego/v4/providers/dns/ucloud"
	"github.com/go-acme/lego/v4/providers/dns/ultradns"
	"github.com/go-acme/lego/v4/providers/dns/uniteddomains"
	"github.com/go-acme/lego/v4/providers/dns/variomedia"
	"github.com/go-acme/lego/v4/providers/dns/vegadns"
	"github.com/go-acme/lego/v4/providers/dns/vercel"
	"github.com/go-acme/lego/v4/providers/dns/versio"
	"github.com/go-acme/lego/v4/providers/dns/vinyldns"
	"github.com/go-acme/lego/v4/providers/dns/virtualname"
	"github.com/go-acme/lego/v4/providers/dns/vkcloud"
	"github.com/go-acme/lego/v4/providers/dns/volcengine"
	"github.com/go-acme/lego/v4/providers/dns/vscale"
	"github.com/go-acme/lego/v4/providers/dns/vultr"
	"github.com/go-acme/lego/v4/providers/dns/webnames"
	"github.com/go-acme/lego/v4/providers/dns/webnamesca"
	"github.com/go-acme/lego/v4/providers/dns/websupport"
	"github.com/go-acme/lego/v4/providers/dns/wedos"
	"github.com/go-acme/lego/v4/providers/dns/westcn"
	"github.com/go-acme/lego/v4/providers/dns/yandex"
	"github.com/go-acme/lego/v4/providers/dns/yandex360"
	"github.com/go-acme/lego/v4/providers/dns/yandexcloud"
	"github.com/go-acme/lego/v4/providers/dns/zoneedit"
	"github.com/go-acme/lego/v4/providers/dns/zoneee"
	"github.com/go-acme/lego/v4/providers/dns/zonomi"
	ocicommon "github.com/nrdcg/oci-go-sdk/common/v1065"
	"golang.org/x/oauth2/google"

	"github.com/olivaresai/olivares/core/airgap"
)

// ACMEField describes a provider input without holding its value.
type ACMEField struct {
	Name     string `json:"name"`
	Secret   bool   `json:"secret"`
	Optional bool   `json:"optional,omitempty"`
	File     bool   `json:"file,omitempty"`
}

// ACMEProvider describes the inputs a provider accepts. Each alternative lists
// fields that must be supplied together; at least one alternative must be complete.
type ACMEProvider struct {
	Name         string      `json:"name"`
	Fields       []ACMEField `json:"fields"`
	Alternatives [][]string  `json:"alternatives,omitempty"`
}

type acmeInput struct {
	ACMEField
	target *string
}

func optionalField(input acmeInput) acmeInput {
	input.Optional = true
	return input
}

func publicField(name string, target *string) acmeInput {
	return acmeInput{ACMEField: ACMEField{Name: name}, target: target}
}
func privateField(name string, target *string) acmeInput {
	return acmeInput{ACMEField: ACMEField{Name: name, Secret: true}, target: target}
}

type acmeDefinition struct {
	fields       []ACMEField
	alternatives [][]string
	build        func(map[string]string) (challenge.Provider, error)
}

func typedProvider[C any, P challenge.Provider](defaults func() *C, makeProvider func(*C) (P, error), bind func(*C) []acmeInput, alternatives ...[]string) acmeDefinition {
	inputs := bind(new(C))
	fields := make([]ACMEField, len(inputs))
	for i, in := range inputs {
		fields[i] = in.ACMEField
	}
	return acmeDefinition{fields: fields, alternatives: alternatives, build: func(values map[string]string) (challenge.Provider, error) {
		cfg := defaults()
		for _, in := range bind(cfg) {
			if value, ok := values[in.Name]; ok || !in.Optional || in.Secret {
				*in.target = value
			}
		}
		p, err := makeProvider(cfg)
		if err != nil {
			return nil, errors.New("could not configure the DNS provider; check its settings")
		}
		return p, nil
	}}
}

// The credential names and config bindings match the provider constructors in
// the pinned lego module. Credential values are passed into typed configs in memory.
var acmeCatalog = map[string]acmeDefinition{
	"oraclecloud": {fields: []ACMEField{
		{Name: "OCI_COMPARTMENT_OCID"}, {Name: "OCI_REGION"}, {Name: "OCI_TENANCY_OCID"}, {Name: "OCI_USER_OCID", Secret: true}, {Name: "OCI_FINGERPRINT"},
		{Name: "OCI_PRIVATE_KEY_PATH", Secret: true, File: true}, {Name: "OCI_PRIVATE_KEY_PASSWORD", Secret: true, Optional: true},
	}, build: func(v map[string]string) (challenge.Provider, error) {
		key, err := acmeFileContents(v["OCI_PRIVATE_KEY_PATH"])
		if err != nil {
			return nil, err
		}
		defer clear(key)
		cfg := oraclecloud.NewDefaultConfig()
		cfg.CompartmentID = v["OCI_COMPARTMENT_OCID"]
		var pass *string
		if value := v["OCI_PRIVATE_KEY_PASSWORD"]; value != "" {
			pass = &value
		}
		cfg.OCIConfigProvider = ocicommon.NewRawConfigurationProvider(v["OCI_TENANCY_OCID"], v["OCI_USER_OCID"], v["OCI_REGION"], v["OCI_FINGERPRINT"], string(key), pass)
		return oraclecloud.NewDNSProviderConfig(cfg)
	}},
	"selfhostde": {
		fields: []ACMEField{
			{Name: "SELFHOSTDE_USERNAME", Secret: true},
			{Name: "SELFHOSTDE_PASSWORD", Secret: true},
			{Name: "SELFHOSTDE_RECORDS_MAPPING"},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := selfhostde.NewDefaultConfig()
			cfg.Username = v["SELFHOSTDE_USERNAME"]
			cfg.Password = v["SELFHOSTDE_PASSWORD"]
			cfg.RecordsMapping = map[string]*selfhostde.Seq{}
			for _, record := range strings.Split(strings.ReplaceAll(v["SELFHOSTDE_RECORDS_MAPPING"], " ", ""), ",") {
				parts := strings.Split(record, ":")
				if len(parts) < 2 || len(parts) > 3 || slices.Contains(parts, "") {
					return nil, errors.New("invalid domain and record ID mapping")
				}
				cfg.RecordsMapping[parts[0]] = selfhostde.NewSeq(parts[1:]...)
			}
			return selfhostde.NewDNSProviderConfig(cfg)
		}},
	"dnshomede": {
		fields: []ACMEField{
			{Name: "DNSHOMEDE_CREDENTIALS", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := dnshomede.NewDefaultConfig()
			parsed, err := env.ParsePairs(v["DNSHOMEDE_CREDENTIALS"])
			if err != nil {
				return nil, err
			}
			cfg.Credentials = parsed
			return dnshomede.NewDNSProviderConfig(cfg)
		}},
	"hurricane": {
		fields: []ACMEField{
			{Name: "HURRICANE_TOKENS", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := hurricane.NewDefaultConfig()
			parsed, err := env.ParsePairs(v["HURRICANE_TOKENS"])
			if err != nil {
				return nil, err
			}
			cfg.Credentials = parsed
			return hurricane.NewDNSProviderConfig(cfg)
		}},
	"syse": {
		fields: []ACMEField{
			{Name: "SYSE_CREDENTIALS", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := syse.NewDefaultConfig()
			parsed, err := env.ParsePairs(v["SYSE_CREDENTIALS"])
			if err != nil {
				return nil, err
			}
			cfg.Credentials = parsed
			return syse.NewDNSProviderConfig(cfg)
		}},
	"myaddr": {
		fields: []ACMEField{
			{Name: "MYADDR_PRIVATE_KEYS_MAPPING", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := myaddr.NewDefaultConfig()
			parsed, err := env.ParsePairs(v["MYADDR_PRIVATE_KEYS_MAPPING"])
			if err != nil {
				return nil, err
			}
			cfg.Credentials = parsed
			return myaddr.NewDNSProviderConfig(cfg)
		}},
	"checkdomain": {
		fields: []ACMEField{
			{Name: "CHECKDOMAIN_TOKEN", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := checkdomain.NewDefaultConfig()
			cfg.Token = v["CHECKDOMAIN_TOKEN"]
			cfg.Endpoint, _ = url.Parse("https://api.checkdomain.de")
			return checkdomain.NewDNSProviderConfig(cfg)
		}},
	"pdns": {
		fields: []ACMEField{
			{Name: "PDNS_API_URL"},
			{Name: "PDNS_API_KEY", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := pdns.NewDefaultConfig()
			endpoint, err := acmeHTTPSEndpoint(v["PDNS_API_URL"])
			if err != nil {
				return nil, err
			}
			cfg.Host = endpoint
			cfg.APIKey = v["PDNS_API_KEY"]
			return pdns.NewDNSProviderConfig(cfg)
		}},
	"httpreq": {
		fields: []ACMEField{
			{Name: "HTTPREQ_ENDPOINT"},
			{Name: "HTTPREQ_MODE", Optional: true},
			{Name: "HTTPREQ_USERNAME", Secret: true, Optional: true},
			{Name: "HTTPREQ_PASSWORD", Secret: true, Optional: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := httpreq.NewDefaultConfig()
			endpoint, err := acmeHTTPSEndpoint(v["HTTPREQ_ENDPOINT"])
			if err != nil {
				return nil, err
			}
			cfg.Endpoint = endpoint
			cfg.Mode = v["HTTPREQ_MODE"]
			cfg.Username = v["HTTPREQ_USERNAME"]
			cfg.Password = v["HTTPREQ_PASSWORD"]
			if (cfg.Username == "") != (cfg.Password == "") {
				return nil, errors.New("provide HTTPREQ_USERNAME and HTTPREQ_PASSWORD together")
			}
			return httpreq.NewDNSProviderConfig(cfg)
		}},
	"gcloud": {
		fields: []ACMEField{
			{Name: "GCE_SERVICE_ACCOUNT", Secret: true, Optional: true},
			{Name: "GCE_SERVICE_ACCOUNT_FILE", Secret: true, Optional: true, File: true},
			{Name: "GCE_PROJECT", Optional: true},
		},
		alternatives: [][]string{{"GCE_SERVICE_ACCOUNT"}, {"GCE_SERVICE_ACCOUNT_FILE"}},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := gcloud.NewDefaultConfig()
			value := v["GCE_SERVICE_ACCOUNT_FILE"]
			if value == "" {
				value = v["GCE_SERVICE_ACCOUNT"]
			}
			raw := []byte(value)
			defer clear(raw)
			var account struct {
				Type    string `json:"type"`
				Project string `json:"project_id"`
			}
			if err := json.Unmarshal(raw, &account); err != nil || account.Type != "service_account" {
				return nil, errors.New("invalid service account")
			}
			conf, err := google.JWTConfigFromJSON(raw, "https://www.googleapis.com/auth/ndev.clouddns.readwrite")
			if err != nil {
				return nil, err
			}
			cfg.Project = v["GCE_PROJECT"]
			if cfg.Project == "" {
				cfg.Project = account.Project
			}
			cfg.Debug = false
			cfg.HTTPClient = conf.Client(context.Background())
			return gcloud.NewDNSProviderConfig(cfg)
		}},
	"joker": {
		fields: []ACMEField{
			{Name: "JOKER_API_MODE", Optional: true},
			{Name: "JOKER_API_KEY", Secret: true, Optional: true},
			{Name: "JOKER_USERNAME", Secret: true, Optional: true},
			{Name: "JOKER_PASSWORD", Secret: true, Optional: true},
		},
		alternatives: [][]string{
			{"JOKER_API_KEY"},
			{"JOKER_USERNAME", "JOKER_PASSWORD"},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := joker.NewDefaultConfig()
			cfg.Debug = false
			cfg.APIMode = v["JOKER_API_MODE"]
			cfg.APIKey = v["JOKER_API_KEY"]
			cfg.Username = v["JOKER_USERNAME"]
			cfg.Password = v["JOKER_PASSWORD"]
			return joker.NewDNSProviderConfig(cfg)
		}},
	"nicmanager": {
		fields: []ACMEField{
			{Name: "NICMANAGER_API_PASSWORD", Secret: true},
			{Name: "NICMANAGER_API_EMAIL", Secret: true, Optional: true},
			{Name: "NICMANAGER_API_LOGIN", Secret: true, Optional: true},
			{Name: "NICMANAGER_API_USERNAME", Secret: true, Optional: true},
			{Name: "NICMANAGER_API_OTP", Secret: true, Optional: true},
		},
		alternatives: [][]string{
			{"NICMANAGER_API_EMAIL"},
			{"NICMANAGER_API_LOGIN", "NICMANAGER_API_USERNAME"},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := nicmanager.NewDefaultConfig()
			cfg.Mode = "anycast"
			cfg.Password = v["NICMANAGER_API_PASSWORD"]
			cfg.Email = v["NICMANAGER_API_EMAIL"]
			cfg.Login = v["NICMANAGER_API_LOGIN"]
			cfg.Username = v["NICMANAGER_API_USERNAME"]
			cfg.OTPSecret = v["NICMANAGER_API_OTP"]
			return nicmanager.NewDNSProviderConfig(cfg)
		}},
	"ovh": {
		fields: []ACMEField{
			{Name: "OVH_ENDPOINT", Optional: true},
			{Name: "OVH_APPLICATION_KEY", Secret: true, Optional: true},
			{Name: "OVH_APPLICATION_SECRET", Secret: true, Optional: true},
			{Name: "OVH_CONSUMER_KEY", Secret: true, Optional: true},
			{Name: "OVH_CLIENT_ID", Secret: true, Optional: true},
			{Name: "OVH_CLIENT_SECRET", Secret: true, Optional: true},
			{Name: "OVH_ACCESS_TOKEN", Secret: true, Optional: true},
		},
		alternatives: [][]string{
			{"OVH_APPLICATION_KEY", "OVH_APPLICATION_SECRET", "OVH_CONSUMER_KEY"},
			{"OVH_CLIENT_ID", "OVH_CLIENT_SECRET"},
			{"OVH_ACCESS_TOKEN"},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := ovh.NewDefaultConfig()
			cfg.APIEndpoint = v["OVH_ENDPOINT"]
			if cfg.APIEndpoint == "" {
				cfg.APIEndpoint = "ovh-eu"
			}
			cfg.ApplicationKey = v["OVH_APPLICATION_KEY"]
			cfg.ApplicationSecret = v["OVH_APPLICATION_SECRET"]
			cfg.ConsumerKey = v["OVH_CONSUMER_KEY"]
			cfg.AccessToken = v["OVH_ACCESS_TOKEN"]
			if v["OVH_CLIENT_ID"] != "" {
				cfg.OAuth2Config = &ovh.OAuth2Config{ClientID: v["OVH_CLIENT_ID"], ClientSecret: v["OVH_CLIENT_SECRET"]}
			}
			return ovh.NewDNSProviderConfig(cfg)
		}},
	"vkcloud": {
		fields: []ACMEField{
			{Name: "VK_CLOUD_PROJECT_ID"},
			{Name: "VK_CLOUD_USERNAME", Secret: true},
			{Name: "VK_CLOUD_PASSWORD", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := vkcloud.NewDefaultConfig()
			cfg.DomainName = "users"
			cfg.IdentityEndpoint = "https://infra.mail.ru/identity/v3/"
			cfg.DNSEndpoint = "https://mcs.mail.ru/public-dns/v2/dns"
			cfg.ProjectID = v["VK_CLOUD_PROJECT_ID"]
			cfg.Username = v["VK_CLOUD_USERNAME"]
			cfg.Password = v["VK_CLOUD_PASSWORD"]
			return vkcloud.NewDNSProviderConfig(cfg)
		}},
	"yandex360": {
		fields: []ACMEField{
			{Name: "YANDEX360_ORG_ID"},
			{Name: "YANDEX360_OAUTH_TOKEN", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := yandex360.NewDefaultConfig()
			id, err := strconv.ParseInt(v["YANDEX360_ORG_ID"], 10, 64)
			if err != nil || id <= 0 {
				return nil, errors.New("invalid organization ID")
			}
			cfg.OrgID = id
			cfg.OAuthToken = v["YANDEX360_OAUTH_TOKEN"]
			return yandex360.NewDNSProviderConfig(cfg)
		}},
	"edgedns": {
		fields: []ACMEField{
			{Name: "AKAMAI_HOST"},
			{Name: "AKAMAI_CLIENT_TOKEN", Secret: true},
			{Name: "AKAMAI_CLIENT_SECRET", Secret: true},
			{Name: "AKAMAI_ACCESS_TOKEN", Secret: true},
		},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg := edgedns.NewDefaultConfig()
			cfg.Host = v["AKAMAI_HOST"]
			cfg.ClientToken = v["AKAMAI_CLIENT_TOKEN"]
			cfg.ClientSecret = v["AKAMAI_CLIENT_SECRET"]
			cfg.AccessToken = v["AKAMAI_ACCESS_TOKEN"]
			return edgedns.NewDNSProviderConfig(cfg)
		}},
	"alidns": typedProvider(alidns.NewDefaultConfig, alidns.NewDNSProviderConfig, func(cfg *alidns.Config) []acmeInput {
		return []acmeInput{
			privateField(alidns.EnvAccessKey, &cfg.APIKey),
			privateField(alidns.EnvSecretKey, &cfg.SecretKey),
			optionalField(privateField(alidns.EnvSecurityToken, &cfg.SecurityToken)),
			optionalField(publicField(alidns.EnvRegionID, &cfg.RegionID)),
			optionalField(publicField(alidns.EnvLine, &cfg.Line)),
		}
	}),
	"aliesa": typedProvider(aliesa.NewDefaultConfig, aliesa.NewDNSProviderConfig, func(cfg *aliesa.Config) []acmeInput {
		return []acmeInput{
			privateField(aliesa.EnvAccessKey, &cfg.APIKey),
			privateField(aliesa.EnvSecretKey, &cfg.SecretKey),
			optionalField(privateField(aliesa.EnvSecurityToken, &cfg.SecurityToken)),
			optionalField(publicField(aliesa.EnvRegionID, &cfg.RegionID)),
		}
	}),
	"alwaysdata": typedProvider(alwaysdata.NewDefaultConfig, alwaysdata.NewDNSProviderConfig, func(cfg *alwaysdata.Config) []acmeInput {
		return []acmeInput{
			privateField(alwaysdata.EnvAPIKey, &cfg.APIKey),
			optionalField(privateField(alwaysdata.EnvAccount, &cfg.Account)),
		}
	}),
	"anexia": typedProvider(anexia.NewDefaultConfig, anexia.NewDNSProviderConfig, func(cfg *anexia.Config) []acmeInput {
		return []acmeInput{
			privateField(anexia.EnvToken, &cfg.Token),
		}
	}),
	"auroradns": typedProvider(auroradns.NewDefaultConfig, auroradns.NewDNSProviderConfig, func(cfg *auroradns.Config) []acmeInput {
		return []acmeInput{
			privateField(auroradns.EnvAPIKey, &cfg.APIKey),
			privateField(auroradns.EnvSecret, &cfg.Secret),
		}
	}),
	"cloudns": typedProvider(cloudns.NewDefaultConfig, cloudns.NewDNSProviderConfig, func(cfg *cloudns.Config) []acmeInput {
		return []acmeInput{
			optionalField(privateField(cloudns.EnvAuthID, &cfg.AuthID)),
			optionalField(privateField(cloudns.EnvSubAuthID, &cfg.SubAuthID)),
			privateField(cloudns.EnvAuthPassword, &cfg.AuthPassword),
		}
	}, []string{cloudns.EnvAuthID}, []string{cloudns.EnvSubAuthID}),
	"derak": typedProvider(derak.NewDefaultConfig, derak.NewDNSProviderConfig, func(cfg *derak.Config) []acmeInput {
		return []acmeInput{
			privateField(derak.EnvAPIKey, &cfg.APIKey),
			optionalField(publicField(derak.EnvWebsiteID, &cfg.WebsiteID)),
		}
	}),
	"dnsimple": typedProvider(dnsimple.NewDefaultConfig, dnsimple.NewDNSProviderConfig, func(cfg *dnsimple.Config) []acmeInput {
		cfg.Debug = false
		return []acmeInput{
			privateField(dnsimple.EnvOAuthToken, &cfg.AccessToken),
		}
	}),
	"dnsmadeeasy": typedProvider(dnsmadeeasy.NewDefaultConfig, dnsmadeeasy.NewDNSProviderConfig, func(cfg *dnsmadeeasy.Config) []acmeInput {
		return []acmeInput{
			privateField(dnsmadeeasy.EnvAPIKey, &cfg.APIKey),
			privateField(dnsmadeeasy.EnvAPISecret, &cfg.APISecret),
		}
	}),
	"easydns": typedProvider(easydns.NewDefaultConfig, easydns.NewDNSProviderConfig, func(cfg *easydns.Config) []acmeInput {
		return []acmeInput{
			privateField(easydns.EnvToken, &cfg.Token),
			privateField(easydns.EnvKey, &cfg.Key),
		}
	}),
	"edgeone": typedProvider(edgeone.NewDefaultConfig, edgeone.NewDNSProviderConfig, func(cfg *edgeone.Config) []acmeInput {
		return []acmeInput{
			privateField(edgeone.EnvSecretID, &cfg.SecretID),
			privateField(edgeone.EnvSecretKey, &cfg.SecretKey),
			optionalField(privateField(edgeone.EnvSessionToken, &cfg.SessionToken)),
			optionalField(publicField(edgeone.EnvRegion, &cfg.Region)),
		}
	}),
	"efficientip": typedProvider(efficientip.NewDefaultConfig, efficientip.NewDNSProviderConfig, func(cfg *efficientip.Config) []acmeInput {
		return []acmeInput{
			privateField(efficientip.EnvUsername, &cfg.Username),
			privateField(efficientip.EnvPassword, &cfg.Password),
			publicField(efficientip.EnvHostname, &cfg.Hostname),
			publicField(efficientip.EnvDNSName, &cfg.DNSName),
			optionalField(publicField(efficientip.EnvViewName, &cfg.ViewName)),
		}
	}),
	"exoscale": typedProvider(func() *exoscale.Config {
		cfg := exoscale.NewDefaultConfig()
		cfg.Endpoint = string(egoscale.CHGva2)
		return cfg
	}, exoscale.NewDNSProviderConfig, func(cfg *exoscale.Config) []acmeInput {
		return []acmeInput{
			privateField(exoscale.EnvAPIKey, &cfg.APIKey),
			privateField(exoscale.EnvAPISecret, &cfg.APISecret),
		}
	}),
	"f5xc": typedProvider(f5xc.NewDefaultConfig, f5xc.NewDNSProviderConfig, func(cfg *f5xc.Config) []acmeInput {
		return []acmeInput{
			privateField(f5xc.EnvToken, &cfg.APIToken),
			publicField(f5xc.EnvTenantName, &cfg.TenantName),
			publicField(f5xc.EnvGroupName, &cfg.GroupName),
			optionalField(publicField(f5xc.EnvServer, &cfg.Server)),
		}
	}),
	"gandiv5": typedProvider(gandiv5.NewDefaultConfig, gandiv5.NewDNSProviderConfig, func(cfg *gandiv5.Config) []acmeInput {
		return []acmeInput{
			optionalField(privateField(gandiv5.EnvPersonalAccessToken, &cfg.PersonalAccessToken)),
			optionalField(privateField(gandiv5.EnvAPIKey, &cfg.APIKey)),
		}
	}, []string{gandiv5.EnvPersonalAccessToken}, []string{gandiv5.EnvAPIKey}),
	"gigahostno": typedProvider(gigahostno.NewDefaultConfig, gigahostno.NewDNSProviderConfig, func(cfg *gigahostno.Config) []acmeInput {
		return []acmeInput{
			privateField(gigahostno.EnvUsername, &cfg.Username),
			privateField(gigahostno.EnvPassword, &cfg.Password),
			optionalField(privateField(gigahostno.EnvSecret, &cfg.Secret)),
		}
	}),
	"hetzner": typedProvider(hetzner.NewDefaultConfig, hetzner.NewDNSProviderConfig, func(cfg *hetzner.Config) []acmeInput {
		return []acmeInput{
			privateField(hetzner.EnvAPIToken, &cfg.APIToken),
		}
	}),
	"hosttech": typedProvider(hosttech.NewDefaultConfig, hosttech.NewDNSProviderConfig, func(cfg *hosttech.Config) []acmeInput {
		return []acmeInput{
			privateField(hosttech.EnvAPIKey, &cfg.APIKey),
		}
	}),
	"ibmcloud": typedProvider(ibmcloud.NewDefaultConfig, ibmcloud.NewDNSProviderConfig, func(cfg *ibmcloud.Config) []acmeInput {
		cfg.Debug = false
		return []acmeInput{
			privateField(ibmcloud.EnvUsername, &cfg.Username),
			privateField(ibmcloud.EnvAPIKey, &cfg.APIKey),
		}
	}),
	"inwx": typedProvider(inwx.NewDefaultConfig, inwx.NewDNSProviderConfig, func(cfg *inwx.Config) []acmeInput {
		return []acmeInput{
			privateField(inwx.EnvUsername, &cfg.Username),
			privateField(inwx.EnvPassword, &cfg.Password),
			optionalField(privateField(inwx.EnvSharedSecret, &cfg.SharedSecret)),
		}
	}),
	"ispconfig": typedProvider(ispconfig.NewDefaultConfig, ispconfig.NewDNSProviderConfig, func(cfg *ispconfig.Config) []acmeInput {
		return []acmeInput{
			publicField(ispconfig.EnvServerURL, &cfg.ServerURL),
			privateField(ispconfig.EnvUsername, &cfg.Username),
			privateField(ispconfig.EnvPassword, &cfg.Password),
		}
	}),
	"jdcloud": typedProvider(func() *jdcloud.Config { cfg := jdcloud.NewDefaultConfig(); cfg.RegionID = "cn-north-1"; return cfg }, jdcloud.NewDNSProviderConfig, func(cfg *jdcloud.Config) []acmeInput {
		return []acmeInput{
			privateField(jdcloud.EnvAccessKeyID, &cfg.AccessKeyID),
			privateField(jdcloud.EnvAccessKeySecret, &cfg.AccessKeySecret),
			optionalField(publicField(jdcloud.EnvRegionID, &cfg.RegionID)),
		}
	}),
	"liara": typedProvider(liara.NewDefaultConfig, liara.NewDNSProviderConfig, func(cfg *liara.Config) []acmeInput {
		return []acmeInput{
			privateField(liara.EnvAPIKey, &cfg.APIKey),
			optionalField(publicField(liara.EnvTeamID, &cfg.TeamID)),
		}
	}),
	"liquidweb": typedProvider(liquidweb.NewDefaultConfig, liquidweb.NewDNSProviderConfig, func(cfg *liquidweb.Config) []acmeInput {
		return []acmeInput{
			privateField("LWAPI_USERNAME", &cfg.Username),
			privateField("LWAPI_PASSWORD", &cfg.Password),
			optionalField(publicField(liquidweb.EnvZone, &cfg.Zone)),
		}
	}),
	"loopia": typedProvider(loopia.NewDefaultConfig, loopia.NewDNSProviderConfig, func(cfg *loopia.Config) []acmeInput {
		return []acmeInput{
			privateField(loopia.EnvAPIUser, &cfg.APIUser),
			privateField(loopia.EnvAPIPassword, &cfg.APIPassword),
		}
	}),
	"mythicbeasts": {
		fields: []ACMEField{{Name: mythicbeasts.EnvUserName, Secret: true}, {Name: mythicbeasts.EnvPassword, Secret: true}},
		build: func(v map[string]string) (challenge.Provider, error) {
			cfg, err := mythicbeasts.NewDefaultConfig()
			if err != nil {
				return nil, err
			}
			cfg.UserName, cfg.Password = v[mythicbeasts.EnvUserName], v[mythicbeasts.EnvPassword]
			return mythicbeasts.NewDNSProviderConfig(cfg)
		},
	},
	"namedotcom": typedProvider(namedotcom.NewDefaultConfig, namedotcom.NewDNSProviderConfig, func(cfg *namedotcom.Config) []acmeInput {
		return []acmeInput{
			privateField(namedotcom.EnvUsername, &cfg.Username),
			privateField(namedotcom.EnvAPIToken, &cfg.APIToken),
			optionalField(publicField(namedotcom.EnvServer, &cfg.Server)),
		}
	}),
	"namesurfer": typedProvider(namesurfer.NewDefaultConfig, namesurfer.NewDNSProviderConfig, func(cfg *namesurfer.Config) []acmeInput {
		return []acmeInput{
			publicField(namesurfer.EnvBaseURL, &cfg.BaseURL),
			privateField(namesurfer.EnvAPIKey, &cfg.APIKey),
			privateField(namesurfer.EnvAPISecret, &cfg.APISecret),
			optionalField(publicField(namesurfer.EnvView, &cfg.View)),
		}
	}),
	"nicru": typedProvider(nicru.NewDefaultConfig, nicru.NewDNSProviderConfig, func(cfg *nicru.Config) []acmeInput {
		return []acmeInput{
			privateField(nicru.EnvUsername, &cfg.Username),
			privateField(nicru.EnvPassword, &cfg.Password),
			publicField(nicru.EnvServiceID, &cfg.ServiceID),
			privateField(nicru.EnvSecret, &cfg.Secret),
		}
	}),
	"nifcloud": typedProvider(nifcloud.NewDefaultConfig, nifcloud.NewDNSProviderConfig, func(cfg *nifcloud.Config) []acmeInput {
		return []acmeInput{
			privateField(nifcloud.EnvAccessKeyID, &cfg.AccessKey),
			privateField(nifcloud.EnvSecretAccessKey, &cfg.SecretKey),
		}
	}),
	"regru": typedProvider(regru.NewDefaultConfig, regru.NewDNSProviderConfig, func(cfg *regru.Config) []acmeInput {
		return []acmeInput{
			privateField(regru.EnvUsername, &cfg.Username),
			privateField(regru.EnvPassword, &cfg.Password),
		}
	}),
	"route53": typedProvider(route53.NewDefaultConfig, route53.NewDNSProviderConfig, func(cfg *route53.Config) []acmeInput {
		return []acmeInput{
			privateField(route53.EnvAccessKeyID, &cfg.AccessKeyID),
			privateField(route53.EnvSecretAccessKey, &cfg.SecretAccessKey),
			optionalField(privateField("AWS_SESSION_TOKEN", &cfg.SessionToken)),
			optionalField(publicField(route53.EnvRegion, &cfg.Region)),
			optionalField(publicField(route53.EnvHostedZoneID, &cfg.HostedZoneID)),
			optionalField(publicField(route53.EnvAssumeRoleArn, &cfg.AssumeRoleArn)),
			optionalField(privateField(route53.EnvExternalID, &cfg.ExternalID)),
		}
	}),
	"scaleway": typedProvider(scaleway.NewDefaultConfig, scaleway.NewDNSProviderConfig, func(cfg *scaleway.Config) []acmeInput {
		return []acmeInput{
			privateField(scaleway.EnvSecretKey, &cfg.Token),
			optionalField(publicField("SCW_PROJECT_ID", &cfg.ProjectID)),
		}
	}),
	"selectelv2": typedProvider(selectelv2.NewDefaultConfig, selectelv2.NewDNSProviderConfig, func(cfg *selectelv2.Config) []acmeInput {
		return []acmeInput{
			privateField(selectelv2.EnvUsernameOS, &cfg.Username),
			privateField(selectelv2.EnvPasswordOS, &cfg.Password),
			publicField(selectelv2.EnvDomainName, &cfg.DomainName),
			publicField(selectelv2.EnvProjectID, &cfg.ProjectID),
			optionalField(publicField(selectelv2.EnvUserDomainName, &cfg.UserDomainName)),
		}
	}),
	"tencentcloud": typedProvider(tencentcloud.NewDefaultConfig, tencentcloud.NewDNSProviderConfig, func(cfg *tencentcloud.Config) []acmeInput {
		return []acmeInput{
			privateField(tencentcloud.EnvSecretID, &cfg.SecretID),
			privateField(tencentcloud.EnvSecretKey, &cfg.SecretKey),
			optionalField(privateField(tencentcloud.EnvSessionToken, &cfg.SessionToken)),
			optionalField(publicField(tencentcloud.EnvRegion, &cfg.Region)),
		}
	}),
	"ucloud": typedProvider(ucloud.NewDefaultConfig, ucloud.NewDNSProviderConfig, func(cfg *ucloud.Config) []acmeInput {
		return []acmeInput{
			privateField(ucloud.EnvPublicKey, &cfg.PublicKey),
			privateField(ucloud.EnvPrivateKey, &cfg.PrivateKey),
			optionalField(publicField(ucloud.EnvRegion, &cfg.Region)),
			optionalField(publicField(ucloud.EnvProjectID, &cfg.ProjectID)),
		}
	}),
	"vegadns": typedProvider(vegadns.NewDefaultConfig, vegadns.NewDNSProviderConfig, func(cfg *vegadns.Config) []acmeInput {
		return []acmeInput{
			publicField(vegadns.EnvURL, &cfg.BaseURL),
			privateField(vegadns.EnvKey, &cfg.APIKey),
			privateField(vegadns.EnvSecret, &cfg.APISecret),
		}
	}),
	"vercel": typedProvider(vercel.NewDefaultConfig, vercel.NewDNSProviderConfig, func(cfg *vercel.Config) []acmeInput {
		return []acmeInput{
			privateField(vercel.EnvAuthToken, &cfg.AuthToken),
			optionalField(publicField(vercel.EnvTeamID, &cfg.TeamID)),
		}
	}),
	"vinyldns": typedProvider(vinyldns.NewDefaultConfig, vinyldns.NewDNSProviderConfig, func(cfg *vinyldns.Config) []acmeInput {
		return []acmeInput{
			privateField(vinyldns.EnvAccessKey, &cfg.AccessKey),
			privateField(vinyldns.EnvSecretKey, &cfg.SecretKey),
			publicField(vinyldns.EnvHost, &cfg.Host),
		}
	}),
	"webnames": typedProvider(webnames.NewDefaultConfig, webnames.NewDNSProviderConfig, func(cfg *webnames.Config) []acmeInput {
		return []acmeInput{
			privateField(webnames.EnvAPIKey, &cfg.APIKey),
		}
	}),
	"zoneedit": typedProvider(zoneedit.NewDefaultConfig, zoneedit.NewDNSProviderConfig, func(cfg *zoneedit.Config) []acmeInput {
		return []acmeInput{
			privateField(zoneedit.EnvUser, &cfg.User),
			privateField(zoneedit.EnAuthToken, &cfg.AuthToken),
		}
	}),
	"zoneee": typedProvider(zoneee.NewDefaultConfig, zoneee.NewDNSProviderConfig, func(cfg *zoneee.Config) []acmeInput {
		return []acmeInput{
			privateField(zoneee.EnvAPIUser, &cfg.Username),
			privateField(zoneee.EnvAPIKey, &cfg.APIKey),
		}
	}),
	"azuredns": {
		fields: []ACMEField{
			{Name: azuredns.EnvTenantID}, {Name: azuredns.EnvClientID, Secret: true},
			{Name: azuredns.EnvClientSecret, Secret: true, Optional: true},
			{Name: "AZURE_CLIENT_CERTIFICATE_PATH", Secret: true, Optional: true, File: true},
			{Name: "AZURE_CLIENT_CERTIFICATE_PASSWORD", Secret: true, Optional: true},
			{Name: azuredns.EnvSubscriptionID, Optional: true}, {Name: azuredns.EnvResourceGroup, Optional: true}, {Name: azuredns.EnvZoneName, Optional: true},
		},
		alternatives: [][]string{{azuredns.EnvClientSecret}, {"AZURE_CLIENT_CERTIFICATE_PATH"}},
		build:        newAzureDNSProvider,
	},
	"rfc2136": typedProvider(rfc2136.NewDefaultConfig, newRFC2136Provider, func(cfg *rfc2136.Config) []acmeInput {
		return []acmeInput{
			publicField(rfc2136.EnvNameserver, &cfg.Nameserver),
			optionalField(publicField(rfc2136.EnvTSIGKey, &cfg.TSIGKey)),
			optionalField(privateField(rfc2136.EnvTSIGSecret, &cfg.TSIGSecret)),
			optionalField(publicField(rfc2136.EnvTSIGAlgorithm, &cfg.TSIGAlgorithm)),
			optionalField(publicField(rfc2136.EnvTSIGGSSRealm, &cfg.TSIGGSSRealm)),
			optionalField(privateField(rfc2136.EnvTSIGGSSUsername, &cfg.TSIGGSSUsername)),
			optionalField(privateField(rfc2136.EnvTSIGGSSPassword, &cfg.TSIGGSSPassword)),
		}
	}),
	"cloudflare": typedProvider(cloudflare.NewDefaultConfig, cloudflare.NewDNSProviderConfig, func(cfg *cloudflare.Config) []acmeInput {
		return []acmeInput{
			optionalField(privateField("CF_DNS_API_TOKEN", &cfg.AuthToken)),
			optionalField(privateField("CF_ZONE_API_TOKEN", &cfg.ZoneToken)),
			optionalField(privateField("CF_API_EMAIL", &cfg.AuthEmail)),
			optionalField(privateField("CF_API_KEY", &cfg.AuthKey)),
		}
	}, []string{"CF_DNS_API_TOKEN"}, []string{"CF_API_EMAIL", "CF_API_KEY"}),
	"active24": typedProvider(active24.NewDefaultConfig, active24.NewDNSProviderConfig, func(cfg *active24.Config) []acmeInput {
		return []acmeInput{
			privateField("ACTIVE24_API_KEY", &cfg.APIKey),
			privateField("ACTIVE24_SECRET", &cfg.Secret),
		}
	}),
	"allinkl": typedProvider(allinkl.NewDefaultConfig, allinkl.NewDNSProviderConfig, func(cfg *allinkl.Config) []acmeInput {
		return []acmeInput{
			privateField("ALL_INKL_LOGIN", &cfg.Login),
			privateField("ALL_INKL_PASSWORD", &cfg.Password),
		}
	}),
	"artfiles": typedProvider(artfiles.NewDefaultConfig, artfiles.NewDNSProviderConfig, func(cfg *artfiles.Config) []acmeInput {
		return []acmeInput{
			privateField("ARTFILES_USERNAME", &cfg.Username),
			privateField("ARTFILES_PASSWORD", &cfg.Password),
		}
	}),
	"arvancloud": typedProvider(arvancloud.NewDefaultConfig, arvancloud.NewDNSProviderConfig, func(cfg *arvancloud.Config) []acmeInput {
		return []acmeInput{
			privateField("ARVANCLOUD_API_KEY", &cfg.APIKey),
		}
	}),
	"autodns": typedProvider(autodns.NewDefaultConfig, autodns.NewDNSProviderConfig, func(cfg *autodns.Config) []acmeInput {
		return []acmeInput{
			privateField("AUTODNS_API_USER", &cfg.Username),
			privateField("AUTODNS_API_PASSWORD", &cfg.Password),
		}
	}),
	"axelname": typedProvider(axelname.NewDefaultConfig, axelname.NewDNSProviderConfig, func(cfg *axelname.Config) []acmeInput {
		return []acmeInput{
			privateField("AXELNAME_NICKNAME", &cfg.Nickname),
			privateField("AXELNAME_TOKEN", &cfg.Token),
		}
	}),
	"azion": typedProvider(azion.NewDefaultConfig, azion.NewDNSProviderConfig, func(cfg *azion.Config) []acmeInput {
		return []acmeInput{
			privateField("AZION_PERSONAL_TOKEN", &cfg.PersonalToken),
		}
	}),
	"baiducloud": typedProvider(baiducloud.NewDefaultConfig, baiducloud.NewDNSProviderConfig, func(cfg *baiducloud.Config) []acmeInput {
		return []acmeInput{
			privateField("BAIDUCLOUD_ACCESS_KEY_ID", &cfg.AccessKeyID),
			privateField("BAIDUCLOUD_SECRET_ACCESS_KEY", &cfg.SecretAccessKey),
		}
	}),
	"beget": typedProvider(beget.NewDefaultConfig, beget.NewDNSProviderConfig, func(cfg *beget.Config) []acmeInput {
		return []acmeInput{
			privateField("BEGET_USERNAME", &cfg.Username),
			privateField("BEGET_PASSWORD", &cfg.Password),
		}
	}),
	"binarylane": typedProvider(binarylane.NewDefaultConfig, binarylane.NewDNSProviderConfig, func(cfg *binarylane.Config) []acmeInput {
		return []acmeInput{
			privateField("BINARYLANE_API_TOKEN", &cfg.APIToken),
		}
	}),
	"bindman": typedProvider(bindman.NewDefaultConfig, bindman.NewDNSProviderConfig, func(cfg *bindman.Config) []acmeInput {
		return []acmeInput{
			publicField("BINDMAN_MANAGER_ADDRESS", &cfg.BaseURL),
		}
	}),
	"bluecat": typedProvider(bluecat.NewDefaultConfig, bluecat.NewDNSProviderConfig, func(cfg *bluecat.Config) []acmeInput {
		cfg.Debug = false
		return []acmeInput{
			publicField("BLUECAT_SERVER_URL", &cfg.BaseURL),
			privateField("BLUECAT_USER_NAME", &cfg.UserName),
			privateField("BLUECAT_PASSWORD", &cfg.Password),
			publicField("BLUECAT_CONFIG_NAME", &cfg.ConfigName),
			publicField("BLUECAT_DNS_VIEW", &cfg.DNSView),
		}
	}),
	"bluecatv2": typedProvider(bluecatv2.NewDefaultConfig, bluecatv2.NewDNSProviderConfig, func(cfg *bluecatv2.Config) []acmeInput {
		return []acmeInput{
			publicField("BLUECATV2_SERVER_URL", &cfg.ServerURL),
			privateField("BLUECATV2_USERNAME", &cfg.Username),
			privateField("BLUECATV2_PASSWORD", &cfg.Password),
			publicField("BLUECATV2_CONFIG_NAME", &cfg.ConfigName),
			publicField("BLUECATV2_VIEW_NAME", &cfg.ViewName),
		}
	}),
	"bookmyname": typedProvider(bookmyname.NewDefaultConfig, bookmyname.NewDNSProviderConfig, func(cfg *bookmyname.Config) []acmeInput {
		return []acmeInput{
			privateField("BOOKMYNAME_USERNAME", &cfg.Username),
			privateField("BOOKMYNAME_PASSWORD", &cfg.Password),
		}
	}),
	"brandit": typedProvider(brandit.NewDefaultConfig, brandit.NewDNSProviderConfig, func(cfg *brandit.Config) []acmeInput {
		return []acmeInput{
			privateField("BRANDIT_API_KEY", &cfg.APIKey),
			privateField("BRANDIT_API_USERNAME", &cfg.APIUsername),
		}
	}),
	"bunny": typedProvider(bunny.NewDefaultConfig, bunny.NewDNSProviderConfig, func(cfg *bunny.Config) []acmeInput {
		return []acmeInput{
			privateField("BUNNY_API_KEY", &cfg.APIKey),
		}
	}),
	"civo": typedProvider(civo.NewDefaultConfig, civo.NewDNSProviderConfig, func(cfg *civo.Config) []acmeInput {
		return []acmeInput{
			privateField("CIVO_TOKEN", &cfg.Token),
		}
	}),
	"clouddns": typedProvider(clouddns.NewDefaultConfig, clouddns.NewDNSProviderConfig, func(cfg *clouddns.Config) []acmeInput {
		return []acmeInput{
			privateField("CLOUDDNS_CLIENT_ID", &cfg.ClientID),
			privateField("CLOUDDNS_EMAIL", &cfg.Email),
			privateField("CLOUDDNS_PASSWORD", &cfg.Password),
		}
	}),
	"cloudru": typedProvider(cloudru.NewDefaultConfig, cloudru.NewDNSProviderConfig, func(cfg *cloudru.Config) []acmeInput {
		return []acmeInput{
			publicField("CLOUDRU_SERVICE_INSTANCE_ID", &cfg.ServiceInstanceID),
			privateField("CLOUDRU_KEY_ID", &cfg.KeyID),
			privateField("CLOUDRU_SECRET", &cfg.Secret),
		}
	}),
	"com35": typedProvider(com35.NewDefaultConfig, com35.NewDNSProviderConfig, func(cfg *com35.Config) []acmeInput {
		return []acmeInput{
			privateField("COM35_USERNAME", &cfg.Username),
			privateField("COM35_PASSWORD", &cfg.Password),
		}
	}),
	"conoha": typedProvider(conoha.NewDefaultConfig, conoha.NewDNSProviderConfig, func(cfg *conoha.Config) []acmeInput {
		return []acmeInput{
			publicField("CONOHA_TENANT_ID", &cfg.TenantID),
			privateField("CONOHA_API_USERNAME", &cfg.Username),
			privateField("CONOHA_API_PASSWORD", &cfg.Password),
		}
	}),
	"conohav3": typedProvider(conohav3.NewDefaultConfig, conohav3.NewDNSProviderConfig, func(cfg *conohav3.Config) []acmeInput {
		return []acmeInput{
			publicField("CONOHAV3_TENANT_ID", &cfg.TenantID),
			privateField("CONOHAV3_API_USER_ID", &cfg.UserID),
			privateField("CONOHAV3_API_PASSWORD", &cfg.Password),
		}
	}),
	"constellix": typedProvider(constellix.NewDefaultConfig, constellix.NewDNSProviderConfig, func(cfg *constellix.Config) []acmeInput {
		return []acmeInput{
			privateField("CONSTELLIX_API_KEY", &cfg.APIKey),
			privateField("CONSTELLIX_SECRET_KEY", &cfg.SecretKey),
		}
	}),
	"corenetworks": typedProvider(corenetworks.NewDefaultConfig, corenetworks.NewDNSProviderConfig, func(cfg *corenetworks.Config) []acmeInput {
		return []acmeInput{
			privateField("CORENETWORKS_LOGIN", &cfg.Login),
			privateField("CORENETWORKS_PASSWORD", &cfg.Password),
		}
	}),
	"cpanel": typedProvider(cpanel.NewDefaultConfig, cpanel.NewDNSProviderConfig, func(cfg *cpanel.Config) []acmeInput {
		return []acmeInput{
			privateField("CPANEL_USERNAME", &cfg.Username),
			privateField("CPANEL_TOKEN", &cfg.Token),
			publicField("CPANEL_BASE_URL", &cfg.BaseURL),
		}
	}),
	"czechia": typedProvider(czechia.NewDefaultConfig, czechia.NewDNSProviderConfig, func(cfg *czechia.Config) []acmeInput {
		return []acmeInput{
			privateField("CZECHIA_TOKEN", &cfg.Token),
		}
	}),
	"ddnss": typedProvider(ddnss.NewDefaultConfig, ddnss.NewDNSProviderConfig, func(cfg *ddnss.Config) []acmeInput {
		return []acmeInput{
			privateField("DDNSS_KEY", &cfg.Key),
		}
	}),
	"desec": typedProvider(desec.NewDefaultConfig, desec.NewDNSProviderConfig, func(cfg *desec.Config) []acmeInput {
		return []acmeInput{
			privateField("DESEC_TOKEN", &cfg.Token),
		}
	}),
	"digitalocean": typedProvider(digitalocean.NewDefaultConfig, digitalocean.NewDNSProviderConfig, func(cfg *digitalocean.Config) []acmeInput {
		return []acmeInput{
			privateField("DO_AUTH_TOKEN", &cfg.AuthToken),
		}
	}),
	"directadmin": typedProvider(directadmin.NewDefaultConfig, directadmin.NewDNSProviderConfig, func(cfg *directadmin.Config) []acmeInput {
		return []acmeInput{
			publicField("DIRECTADMIN_API_URL", &cfg.BaseURL),
			privateField("DIRECTADMIN_USERNAME", &cfg.Username),
			privateField("DIRECTADMIN_PASSWORD", &cfg.Password),
		}
	}),
	"dnsexit": typedProvider(dnsexit.NewDefaultConfig, dnsexit.NewDNSProviderConfig, func(cfg *dnsexit.Config) []acmeInput {
		return []acmeInput{
			privateField("DNSEXIT_API_KEY", &cfg.APIKey),
		}
	}),
	"dnspod": typedProvider(dnspod.NewDefaultConfig, dnspod.NewDNSProviderConfig, func(cfg *dnspod.Config) []acmeInput {
		return []acmeInput{
			privateField("DNSPOD_API_KEY", &cfg.LoginToken),
		}
	}),
	"dode": typedProvider(dode.NewDefaultConfig, dode.NewDNSProviderConfig, func(cfg *dode.Config) []acmeInput {
		return []acmeInput{
			privateField("DODE_TOKEN", &cfg.Token),
		}
	}),
	"domeneshop": typedProvider(domeneshop.NewDefaultConfig, domeneshop.NewDNSProviderConfig, func(cfg *domeneshop.Config) []acmeInput {
		return []acmeInput{
			privateField("DOMENESHOP_API_TOKEN", &cfg.APIToken),
			privateField("DOMENESHOP_API_SECRET", &cfg.APISecret),
		}
	}),
	"dreamhost": typedProvider(dreamhost.NewDefaultConfig, dreamhost.NewDNSProviderConfig, func(cfg *dreamhost.Config) []acmeInput {
		return []acmeInput{
			privateField("DREAMHOST_API_KEY", &cfg.APIKey),
		}
	}),
	"duckdns": typedProvider(duckdns.NewDefaultConfig, duckdns.NewDNSProviderConfig, func(cfg *duckdns.Config) []acmeInput {
		return []acmeInput{
			privateField("DUCKDNS_TOKEN", &cfg.Token),
		}
	}),
	"dyn": typedProvider(dyn.NewDefaultConfig, dyn.NewDNSProviderConfig, func(cfg *dyn.Config) []acmeInput {
		return []acmeInput{
			privateField("DYN_CUSTOMER_NAME", &cfg.CustomerName),
			privateField("DYN_USER_NAME", &cfg.UserName),
			privateField("DYN_PASSWORD", &cfg.Password),
		}
	}),
	"dyndnsfree": typedProvider(dyndnsfree.NewDefaultConfig, dyndnsfree.NewDNSProviderConfig, func(cfg *dyndnsfree.Config) []acmeInput {
		return []acmeInput{
			privateField("DYNDNSFREE_USERNAME", &cfg.Username),
			privateField("DYNDNSFREE_PASSWORD", &cfg.Password),
		}
	}),
	"dynu": typedProvider(dynu.NewDefaultConfig, dynu.NewDNSProviderConfig, func(cfg *dynu.Config) []acmeInput {
		return []acmeInput{
			privateField("DYNU_API_KEY", &cfg.APIKey),
		}
	}),
	"edgecenter": typedProvider(edgecenter.NewDefaultConfig, edgecenter.NewDNSProviderConfig, func(cfg *edgecenter.Config) []acmeInput {
		return []acmeInput{
			privateField("EDGECENTER_PERMANENT_API_TOKEN", &cfg.APIToken),
		}
	}),
	"epik": typedProvider(epik.NewDefaultConfig, epik.NewDNSProviderConfig, func(cfg *epik.Config) []acmeInput {
		return []acmeInput{
			privateField("EPIK_SIGNATURE", &cfg.Signature),
		}
	}),
	"eurodns": typedProvider(eurodns.NewDefaultConfig, eurodns.NewDNSProviderConfig, func(cfg *eurodns.Config) []acmeInput {
		return []acmeInput{
			publicField("EURODNS_APP_ID", &cfg.ApplicationID),
			privateField("EURODNS_API_KEY", &cfg.APIKey),
		}
	}),
	"excedo": typedProvider(excedo.NewDefaultConfig, excedo.NewDNSProviderConfig, func(cfg *excedo.Config) []acmeInput {
		return []acmeInput{
			publicField("EXCEDO_API_URL", &cfg.APIURL),
			privateField("EXCEDO_API_KEY", &cfg.APIKey),
		}
	}),
	"freemyip": typedProvider(freemyip.NewDefaultConfig, freemyip.NewDNSProviderConfig, func(cfg *freemyip.Config) []acmeInput {
		return []acmeInput{
			privateField("FREEMYIP_TOKEN", &cfg.Token),
		}
	}),
	"gandi": typedProvider(gandi.NewDefaultConfig, gandi.NewDNSProviderConfig, func(cfg *gandi.Config) []acmeInput {
		return []acmeInput{
			privateField("GANDI_API_KEY", &cfg.APIKey),
		}
	}),
	"gcore": typedProvider(gcore.NewDefaultConfig, gcore.NewDNSProviderConfig, func(cfg *gcore.Config) []acmeInput {
		return []acmeInput{
			privateField("GCORE_PERMANENT_API_TOKEN", &cfg.APIToken),
		}
	}),
	"glesys": typedProvider(glesys.NewDefaultConfig, glesys.NewDNSProviderConfig, func(cfg *glesys.Config) []acmeInput {
		return []acmeInput{
			privateField("GLESYS_API_USER", &cfg.APIUser),
			privateField("GLESYS_API_KEY", &cfg.APIKey),
		}
	}),
	"godaddy": typedProvider(godaddy.NewDefaultConfig, godaddy.NewDNSProviderConfig, func(cfg *godaddy.Config) []acmeInput {
		return []acmeInput{
			privateField("GODADDY_API_KEY", &cfg.APIKey),
			privateField("GODADDY_API_SECRET", &cfg.APISecret),
		}
	}),
	"gravity": typedProvider(gravity.NewDefaultConfig, gravity.NewDNSProviderConfig, func(cfg *gravity.Config) []acmeInput {
		return []acmeInput{
			privateField("GRAVITY_USERNAME", &cfg.Username),
			privateField("GRAVITY_PASSWORD", &cfg.Password),
			publicField("GRAVITY_SERVER_URL", &cfg.ServerURL),
		}
	}),
	"hostingde": typedProvider(hostingde.NewDefaultConfig, hostingde.NewDNSProviderConfig, func(cfg *hostingde.Config) []acmeInput {
		return []acmeInput{
			privateField("HOSTINGDE_API_KEY", &cfg.APIKey),
		}
	}),
	"hostinger": typedProvider(hostinger.NewDefaultConfig, hostinger.NewDNSProviderConfig, func(cfg *hostinger.Config) []acmeInput {
		return []acmeInput{
			privateField("HOSTINGER_API_TOKEN", &cfg.APIToken),
		}
	}),
	"hostingnl": typedProvider(hostingnl.NewDefaultConfig, hostingnl.NewDNSProviderConfig, func(cfg *hostingnl.Config) []acmeInput {
		return []acmeInput{
			privateField("HOSTINGNL_API_KEY", &cfg.APIKey),
		}
	}),
	"httpnet": typedProvider(httpnet.NewDefaultConfig, httpnet.NewDNSProviderConfig, func(cfg *httpnet.Config) []acmeInput {
		return []acmeInput{
			privateField("HTTPNET_API_KEY", &cfg.APIKey),
		}
	}),
	"huaweicloud": typedProvider(huaweicloud.NewDefaultConfig, huaweicloud.NewDNSProviderConfig, func(cfg *huaweicloud.Config) []acmeInput {
		return []acmeInput{
			privateField("HUAWEICLOUD_ACCESS_KEY_ID", &cfg.AccessKeyID),
			privateField("HUAWEICLOUD_SECRET_ACCESS_KEY", &cfg.SecretAccessKey),
			publicField("HUAWEICLOUD_REGION", &cfg.Region),
		}
	}),
	"iij": typedProvider(iij.NewDefaultConfig, iij.NewDNSProviderConfig, func(cfg *iij.Config) []acmeInput {
		return []acmeInput{
			privateField("IIJ_API_ACCESS_KEY", &cfg.AccessKey),
			privateField("IIJ_API_SECRET_KEY", &cfg.SecretKey),
			publicField("IIJ_DO_SERVICE_CODE", &cfg.DoServiceCode),
		}
	}),
	"iijdpf": typedProvider(iijdpf.NewDefaultConfig, iijdpf.NewDNSProviderConfig, func(cfg *iijdpf.Config) []acmeInput {
		return []acmeInput{
			privateField("IIJ_DPF_API_TOKEN", &cfg.Token),
			publicField("IIJ_DPF_DPM_SERVICE_CODE", &cfg.ServiceCode),
		}
	}),
	"infoblox": typedProvider(infoblox.NewDefaultConfig, infoblox.NewDNSProviderConfig, func(cfg *infoblox.Config) []acmeInput {
		return []acmeInput{
			publicField("INFOBLOX_HOST", &cfg.Host),
			privateField("INFOBLOX_USERNAME", &cfg.Username),
			privateField("INFOBLOX_PASSWORD", &cfg.Password),
		}
	}),
	"infomaniak": typedProvider(infomaniak.NewDefaultConfig, infomaniak.NewDNSProviderConfig, func(cfg *infomaniak.Config) []acmeInput {
		return []acmeInput{
			privateField("INFOMANIAK_ACCESS_TOKEN", &cfg.AccessToken),
		}
	}),
	"internetbs": typedProvider(internetbs.NewDefaultConfig, internetbs.NewDNSProviderConfig, func(cfg *internetbs.Config) []acmeInput { //nolint:misspell // upstream lego DNS provider for Internet.bs
		return []acmeInput{
			privateField("INTERNET_BS_API_KEY", &cfg.APIKey),
			privateField("INTERNET_BS_PASSWORD", &cfg.Password),
		}
	}),
	"ionos": typedProvider(ionos.NewDefaultConfig, ionos.NewDNSProviderConfig, func(cfg *ionos.Config) []acmeInput {
		return []acmeInput{
			privateField("IONOS_API_KEY", &cfg.APIKey),
		}
	}),
	"ionoscloud": typedProvider(ionoscloud.NewDefaultConfig, ionoscloud.NewDNSProviderConfig, func(cfg *ionoscloud.Config) []acmeInput {
		return []acmeInput{
			privateField("IONOSCLOUD_API_TOKEN", &cfg.APIToken),
		}
	}),
	"ipv64": typedProvider(ipv64.NewDefaultConfig, ipv64.NewDNSProviderConfig, func(cfg *ipv64.Config) []acmeInput {
		return []acmeInput{
			privateField("IPV64_API_KEY", &cfg.APIKey),
		}
	}),
	"ispconfigddns": typedProvider(ispconfigddns.NewDefaultConfig, ispconfigddns.NewDNSProviderConfig, func(cfg *ispconfigddns.Config) []acmeInput {
		return []acmeInput{
			publicField("ISPCONFIG_DDNS_SERVER_URL", &cfg.ServerURL),
			privateField("ISPCONFIG_DDNS_TOKEN", &cfg.Token),
		}
	}),
	"iwantmyname": typedProvider(iwantmyname.NewDefaultConfig, iwantmyname.NewDNSProviderConfig, func(cfg *iwantmyname.Config) []acmeInput {
		return []acmeInput{
			privateField("IWANTMYNAME_USERNAME", &cfg.Username),
			privateField("IWANTMYNAME_PASSWORD", &cfg.Password),
		}
	}),
	"keyhelp": typedProvider(keyhelp.NewDefaultConfig, keyhelp.NewDNSProviderConfig, func(cfg *keyhelp.Config) []acmeInput {
		return []acmeInput{
			publicField("KEYHELP_BASE_URL", &cfg.BaseURL),
			privateField("KEYHELP_API_KEY", &cfg.APIKey),
		}
	}),
	"leaseweb": typedProvider(leaseweb.NewDefaultConfig, leaseweb.NewDNSProviderConfig, func(cfg *leaseweb.Config) []acmeInput {
		return []acmeInput{
			privateField("LEASEWEB_API_KEY", &cfg.APIKey),
		}
	}),
	"limacity": typedProvider(limacity.NewDefaultConfig, limacity.NewDNSProviderConfig, func(cfg *limacity.Config) []acmeInput {
		return []acmeInput{
			privateField("LIMACITY_API_KEY", &cfg.APIKey),
		}
	}),
	"linode": typedProvider(linode.NewDefaultConfig, linode.NewDNSProviderConfig, func(cfg *linode.Config) []acmeInput {
		return []acmeInput{
			privateField("LINODE_TOKEN", &cfg.Token),
		}
	}),
	"luadns": typedProvider(luadns.NewDefaultConfig, luadns.NewDNSProviderConfig, func(cfg *luadns.Config) []acmeInput {
		return []acmeInput{
			privateField("LUADNS_API_USERNAME", &cfg.APIUsername),
			privateField("LUADNS_API_TOKEN", &cfg.APIToken),
		}
	}),
	"mailinabox": typedProvider(mailinabox.NewDefaultConfig, mailinabox.NewDNSProviderConfig, func(cfg *mailinabox.Config) []acmeInput {
		return []acmeInput{
			publicField("MAILINABOX_BASE_URL", &cfg.BaseURL),
			privateField("MAILINABOX_EMAIL", &cfg.Email),
			privateField("MAILINABOX_PASSWORD", &cfg.Password),
		}
	}),
	"manageengine": typedProvider(manageengine.NewDefaultConfig, manageengine.NewDNSProviderConfig, func(cfg *manageengine.Config) []acmeInput {
		return []acmeInput{
			privateField("MANAGEENGINE_CLIENT_ID", &cfg.ClientID),
			privateField("MANAGEENGINE_CLIENT_SECRET", &cfg.ClientSecret),
		}
	}),
	"metaname": typedProvider(metaname.NewDefaultConfig, metaname.NewDNSProviderConfig, func(cfg *metaname.Config) []acmeInput {
		return []acmeInput{
			privateField("METANAME_ACCOUNT_REFERENCE", &cfg.AccountReference),
			privateField("METANAME_API_KEY", &cfg.APIKey),
		}
	}),
	"metaregistrar": typedProvider(metaregistrar.NewDefaultConfig, metaregistrar.NewDNSProviderConfig, func(cfg *metaregistrar.Config) []acmeInput {
		return []acmeInput{
			privateField("METAREGISTRAR_API_TOKEN", &cfg.APIToken),
		}
	}),
	"mijnhost": typedProvider(mijnhost.NewDefaultConfig, mijnhost.NewDNSProviderConfig, func(cfg *mijnhost.Config) []acmeInput {
		return []acmeInput{
			privateField("MIJNHOST_API_KEY", &cfg.APIKey),
		}
	}),
	"mittwald": typedProvider(mittwald.NewDefaultConfig, mittwald.NewDNSProviderConfig, func(cfg *mittwald.Config) []acmeInput {
		return []acmeInput{
			privateField("MITTWALD_TOKEN", &cfg.Token),
		}
	}),
	"mydnsjp": typedProvider(mydnsjp.NewDefaultConfig, mydnsjp.NewDNSProviderConfig, func(cfg *mydnsjp.Config) []acmeInput {
		return []acmeInput{
			privateField("MYDNSJP_MASTER_ID", &cfg.MasterID),
			privateField("MYDNSJP_PASSWORD", &cfg.Password),
		}
	}),
	"namecheap": typedProvider(func() *namecheap.Config {
		cfg := namecheap.NewDefaultConfig()
		if own, ok := cfg.HTTPClient.Transport.(*http.Transport); ok {
			airgap.GuardTransport(own) // its copy of the default transport has a proxy of its own
		}
		return cfg
	}, namecheap.NewDNSProviderConfig, func(cfg *namecheap.Config) []acmeInput {
		cfg.Debug = false
		return []acmeInput{
			privateField("NAMECHEAP_API_USER", &cfg.APIUser),
			privateField("NAMECHEAP_API_KEY", &cfg.APIKey),
		}
	}),
	"namesilo": typedProvider(namesilo.NewDefaultConfig, namesilo.NewDNSProviderConfig, func(cfg *namesilo.Config) []acmeInput {
		return []acmeInput{
			privateField("NAMESILO_API_KEY", &cfg.APIKey),
		}
	}),
	"nearlyfreespeech": typedProvider(nearlyfreespeech.NewDefaultConfig, nearlyfreespeech.NewDNSProviderConfig, func(cfg *nearlyfreespeech.Config) []acmeInput {
		return []acmeInput{
			privateField("NEARLYFREESPEECH_API_KEY", &cfg.APIKey),
			privateField("NEARLYFREESPEECH_LOGIN", &cfg.Login),
		}
	}),
	"neodigit": typedProvider(neodigit.NewDefaultConfig, neodigit.NewDNSProviderConfig, func(cfg *neodigit.Config) []acmeInput {
		return []acmeInput{
			privateField("NEODIGIT_TOKEN", &cfg.Token),
		}
	}),
	"netcup": typedProvider(netcup.NewDefaultConfig, netcup.NewDNSProviderConfig, func(cfg *netcup.Config) []acmeInput {
		return []acmeInput{
			privateField("NETCUP_CUSTOMER_NUMBER", &cfg.Customer),
			privateField("NETCUP_API_KEY", &cfg.Key),
			privateField("NETCUP_API_PASSWORD", &cfg.Password),
		}
	}),
	"netlify": typedProvider(netlify.NewDefaultConfig, netlify.NewDNSProviderConfig, func(cfg *netlify.Config) []acmeInput {
		return []acmeInput{
			privateField("NETLIFY_TOKEN", &cfg.Token),
		}
	}),
	"netnod": typedProvider(netnod.NewDefaultConfig, netnod.NewDNSProviderConfig, func(cfg *netnod.Config) []acmeInput {
		return []acmeInput{
			privateField("NETNOD_TOKEN", &cfg.Token),
		}
	}),
	"njalla": typedProvider(njalla.NewDefaultConfig, njalla.NewDNSProviderConfig, func(cfg *njalla.Config) []acmeInput {
		return []acmeInput{
			privateField("NJALLA_TOKEN", &cfg.Token),
		}
	}),
	"nodion": typedProvider(nodion.NewDefaultConfig, nodion.NewDNSProviderConfig, func(cfg *nodion.Config) []acmeInput {
		return []acmeInput{
			privateField("NODION_API_TOKEN", &cfg.APIToken),
		}
	}),
	"ns1": typedProvider(ns1.NewDefaultConfig, ns1.NewDNSProviderConfig, func(cfg *ns1.Config) []acmeInput {
		return []acmeInput{
			privateField("NS1_API_KEY", &cfg.APIKey),
		}
	}),
	"octenium": typedProvider(octenium.NewDefaultConfig, octenium.NewDNSProviderConfig, func(cfg *octenium.Config) []acmeInput {
		return []acmeInput{
			privateField("OCTENIUM_API_KEY", &cfg.APIKey),
		}
	}),
	"onecloudru": typedProvider(onecloudru.NewDefaultConfig, onecloudru.NewDNSProviderConfig, func(cfg *onecloudru.Config) []acmeInput {
		return []acmeInput{
			privateField("ONECLOUDRU_TOKEN", &cfg.Token),
		}
	}),
	"onlinenet": typedProvider(onlinenet.NewDefaultConfig, onlinenet.NewDNSProviderConfig, func(cfg *onlinenet.Config) []acmeInput {
		return []acmeInput{
			privateField("ONLINENET_API_TOKEN", &cfg.APIToken),
		}
	}),
	"otc": typedProvider(otc.NewDefaultConfig, otc.NewDNSProviderConfig, func(cfg *otc.Config) []acmeInput {
		return []acmeInput{
			publicField("OTC_DOMAIN_NAME", &cfg.DomainName),
			privateField("OTC_USER_NAME", &cfg.UserName),
			privateField("OTC_PASSWORD", &cfg.Password),
			publicField("OTC_PROJECT_NAME", &cfg.ProjectName),
		}
	}),
	"porkbun": typedProvider(porkbun.NewDefaultConfig, porkbun.NewDNSProviderConfig, func(cfg *porkbun.Config) []acmeInput {
		return []acmeInput{
			privateField("PORKBUN_SECRET_API_KEY", &cfg.SecretAPIKey),
			privateField("PORKBUN_API_KEY", &cfg.APIKey),
		}
	}),
	"rackspace": typedProvider(rackspace.NewDefaultConfig, rackspace.NewDNSProviderConfig, func(cfg *rackspace.Config) []acmeInput {
		return []acmeInput{
			privateField("RACKSPACE_USER", &cfg.APIUser),
			privateField("RACKSPACE_API_KEY", &cfg.APIKey),
		}
	}),
	"rainyun": typedProvider(rainyun.NewDefaultConfig, rainyun.NewDNSProviderConfig, func(cfg *rainyun.Config) []acmeInput {
		return []acmeInput{
			privateField("RAINYUN_API_KEY", &cfg.APIKey),
		}
	}),
	"rcodezero": typedProvider(rcodezero.NewDefaultConfig, rcodezero.NewDNSProviderConfig, func(cfg *rcodezero.Config) []acmeInput {
		return []acmeInput{
			privateField("RCODEZERO_API_TOKEN", &cfg.APIToken),
		}
	}),
	"regfish": typedProvider(regfish.NewDefaultConfig, regfish.NewDNSProviderConfig, func(cfg *regfish.Config) []acmeInput {
		return []acmeInput{
			privateField("REGFISH_API_KEY", &cfg.APIKey),
		}
	}),
	"rimuhosting": typedProvider(rimuhosting.NewDefaultConfig, rimuhosting.NewDNSProviderConfig, func(cfg *rimuhosting.Config) []acmeInput {
		return []acmeInput{
			privateField("RIMUHOSTING_API_KEY", &cfg.APIKey),
		}
	}),
	"safedns": typedProvider(safedns.NewDefaultConfig, safedns.NewDNSProviderConfig, func(cfg *safedns.Config) []acmeInput {
		return []acmeInput{
			privateField("SAFEDNS_AUTH_TOKEN", &cfg.AuthToken),
		}
	}),
	"sakuracloud": typedProvider(sakuracloud.NewDefaultConfig, sakuracloud.NewDNSProviderConfig, func(cfg *sakuracloud.Config) []acmeInput {
		return []acmeInput{
			privateField("SAKURACLOUD_ACCESS_TOKEN", &cfg.Token),
			privateField("SAKURACLOUD_ACCESS_TOKEN_SECRET", &cfg.Secret),
		}
	}),
	"selectel": typedProvider(selectel.NewDefaultConfig, selectel.NewDNSProviderConfig, func(cfg *selectel.Config) []acmeInput {
		return []acmeInput{
			privateField("SELECTEL_API_TOKEN", &cfg.Token),
		}
	}),
	"servercow": typedProvider(servercow.NewDefaultConfig, servercow.NewDNSProviderConfig, func(cfg *servercow.Config) []acmeInput {
		return []acmeInput{
			privateField("SERVERCOW_USERNAME", &cfg.Username),
			privateField("SERVERCOW_PASSWORD", &cfg.Password),
		}
	}),
	"shellrent": typedProvider(shellrent.NewDefaultConfig, shellrent.NewDNSProviderConfig, func(cfg *shellrent.Config) []acmeInput {
		return []acmeInput{
			privateField("SHELLRENT_USERNAME", &cfg.Username),
			privateField("SHELLRENT_TOKEN", &cfg.Token),
		}
	}),
	"simply": typedProvider(simply.NewDefaultConfig, simply.NewDNSProviderConfig, func(cfg *simply.Config) []acmeInput {
		return []acmeInput{
			privateField("SIMPLY_ACCOUNT_NAME", &cfg.AccountName),
			privateField("SIMPLY_API_KEY", &cfg.APIKey),
		}
	}),
	"sonic": typedProvider(sonic.NewDefaultConfig, sonic.NewDNSProviderConfig, func(cfg *sonic.Config) []acmeInput {
		return []acmeInput{
			privateField("SONIC_USER_ID", &cfg.UserID),
			privateField("SONIC_API_KEY", &cfg.APIKey),
		}
	}),
	"spaceship": typedProvider(spaceship.NewDefaultConfig, spaceship.NewDNSProviderConfig, func(cfg *spaceship.Config) []acmeInput {
		return []acmeInput{
			privateField("SPACESHIP_API_KEY", &cfg.APIKey),
			privateField("SPACESHIP_API_SECRET", &cfg.APISecret),
		}
	}),
	"stackpath": typedProvider(stackpath.NewDefaultConfig, stackpath.NewDNSProviderConfig, func(cfg *stackpath.Config) []acmeInput {
		return []acmeInput{
			privateField("STACKPATH_CLIENT_ID", &cfg.ClientID),
			privateField("STACKPATH_CLIENT_SECRET", &cfg.ClientSecret),
			publicField("STACKPATH_STACK_ID", &cfg.StackID),
		}
	}),
	"technitium": typedProvider(technitium.NewDefaultConfig, technitium.NewDNSProviderConfig, func(cfg *technitium.Config) []acmeInput {
		return []acmeInput{
			publicField("TECHNITIUM_SERVER_BASE_URL", &cfg.BaseURL),
			privateField("TECHNITIUM_API_TOKEN", &cfg.APIToken),
		}
	}),
	"timewebcloud": typedProvider(timewebcloud.NewDefaultConfig, timewebcloud.NewDNSProviderConfig, func(cfg *timewebcloud.Config) []acmeInput {
		return []acmeInput{
			privateField("TIMEWEBCLOUD_AUTH_TOKEN", &cfg.AuthToken),
		}
	}),
	"todaynic": typedProvider(todaynic.NewDefaultConfig, todaynic.NewDNSProviderConfig, func(cfg *todaynic.Config) []acmeInput {
		return []acmeInput{
			privateField("TODAYNIC_AUTH_USER_ID", &cfg.AuthUserID),
			privateField("TODAYNIC_API_KEY", &cfg.APIKey),
		}
	}),
	"ultradns": typedProvider(ultradns.NewDefaultConfig, ultradns.NewDNSProviderConfig, func(cfg *ultradns.Config) []acmeInput {
		return []acmeInput{
			privateField("ULTRADNS_USERNAME", &cfg.Username),
			privateField("ULTRADNS_PASSWORD", &cfg.Password),
		}
	}),
	"uniteddomains": typedProvider(uniteddomains.NewDefaultConfig, uniteddomains.NewDNSProviderConfig, func(cfg *uniteddomains.Config) []acmeInput {
		return []acmeInput{
			privateField("UNITEDDOMAINS_API_KEY", &cfg.APIKey),
		}
	}),
	"variomedia": typedProvider(variomedia.NewDefaultConfig, variomedia.NewDNSProviderConfig, func(cfg *variomedia.Config) []acmeInput {
		return []acmeInput{
			privateField("VARIOMEDIA_API_TOKEN", &cfg.APIToken),
		}
	}),
	"versio": typedProvider(versio.NewDefaultConfig, versio.NewDNSProviderConfig, func(cfg *versio.Config) []acmeInput {
		return []acmeInput{
			privateField("VERSIO_USERNAME", &cfg.Username),
			privateField("VERSIO_PASSWORD", &cfg.Password),
		}
	}),
	"virtualname": typedProvider(virtualname.NewDefaultConfig, virtualname.NewDNSProviderConfig, func(cfg *virtualname.Config) []acmeInput {
		return []acmeInput{
			privateField("VIRTUALNAME_TOKEN", &cfg.Token),
		}
	}),
	"volcengine": typedProvider(volcengine.NewDefaultConfig, volcengine.NewDNSProviderConfig, func(cfg *volcengine.Config) []acmeInput {
		return []acmeInput{
			privateField("VOLC_ACCESSKEY", &cfg.AccessKey),
			privateField("VOLC_SECRETKEY", &cfg.SecretKey),
		}
	}),
	"vscale": typedProvider(vscale.NewDefaultConfig, vscale.NewDNSProviderConfig, func(cfg *vscale.Config) []acmeInput {
		return []acmeInput{
			privateField("VSCALE_API_TOKEN", &cfg.Token),
		}
	}),
	"vultr": typedProvider(vultr.NewDefaultConfig, vultr.NewDNSProviderConfig, func(cfg *vultr.Config) []acmeInput {
		return []acmeInput{
			privateField("VULTR_API_KEY", &cfg.APIKey),
		}
	}),
	"webnamesca": typedProvider(webnamesca.NewDefaultConfig, webnamesca.NewDNSProviderConfig, func(cfg *webnamesca.Config) []acmeInput {
		return []acmeInput{
			privateField("WEBNAMESCA_API_USER", &cfg.APIUser),
			privateField("WEBNAMESCA_API_KEY", &cfg.APIKey),
		}
	}),
	"websupport": typedProvider(websupport.NewDefaultConfig, websupport.NewDNSProviderConfig, func(cfg *websupport.Config) []acmeInput {
		return []acmeInput{
			privateField("WEBSUPPORT_API_KEY", &cfg.APIKey),
			privateField("WEBSUPPORT_SECRET", &cfg.Secret),
		}
	}),
	"wedos": typedProvider(wedos.NewDefaultConfig, wedos.NewDNSProviderConfig, func(cfg *wedos.Config) []acmeInput {
		return []acmeInput{
			privateField("WEDOS_USERNAME", &cfg.Username),
			privateField("WEDOS_WAPI_PASSWORD", &cfg.Password),
		}
	}),
	"westcn": typedProvider(westcn.NewDefaultConfig, westcn.NewDNSProviderConfig, func(cfg *westcn.Config) []acmeInput {
		return []acmeInput{
			privateField("WESTCN_USERNAME", &cfg.Username),
			privateField("WESTCN_PASSWORD", &cfg.Password),
		}
	}),
	"yandex": typedProvider(yandex.NewDefaultConfig, yandex.NewDNSProviderConfig, func(cfg *yandex.Config) []acmeInput {
		return []acmeInput{
			privateField("YANDEX_PDD_TOKEN", &cfg.PddToken),
		}
	}),
	"yandexcloud": typedProvider(yandexcloud.NewDefaultConfig, yandexcloud.NewDNSProviderConfig, func(cfg *yandexcloud.Config) []acmeInput {
		return []acmeInput{
			privateField("YANDEX_CLOUD_IAM_TOKEN", &cfg.IamToken),
			publicField("YANDEX_CLOUD_FOLDER_ID", &cfg.FolderID),
		}
	}),
	"zonomi": typedProvider(zonomi.NewDefaultConfig, zonomi.NewDNSProviderConfig, func(cfg *zonomi.Config) []acmeInput {
		return []acmeInput{
			privateField("ZONOMI_API_KEY", &cfg.APIKey),
		}
	}),
}

// acmeFields are the fields and alternatives of a provider the engine builds in its own process
// (acmeCatalog) or in the DNS-01 helper (acmeHelperCatalog).
func acmeFields(name string) (fields []ACMEField, alternatives [][]string, ok bool) {
	if def, found := acmeCatalog[name]; found {
		return def.fields, def.alternatives, true
	}
	if def, found := acmeHelperCatalog[name]; found {
		return def.fields, def.alternatives, true
	}
	return nil, nil, false
}

func ACMEProviderCatalog() []ACMEProvider {
	out := make([]ACMEProvider, 0, len(acmeCatalog)+len(acmeHelperCatalog))
	add := func(name string) {
		fields, groups, _ := acmeFields(name)
		alternatives := make([][]string, 0, len(groups))
		for _, group := range groups {
			alternatives = append(alternatives, slices.Clone(group))
		}
		out = append(out, ACMEProvider{Name: name, Fields: slices.Clone(fields), Alternatives: alternatives})
	}
	for name := range acmeCatalog {
		add(name)
	}
	for name := range acmeHelperCatalog {
		add(name)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ACMEFieldProblem returns only fixed text and names declared in the catalog.
func ACMEFieldProblem(name string, values map[string]string) string {
	fields, alternatives, ok := acmeFields(name)
	if !ok {
		return "unknown DNS provider"
	}
	matched := 0
	for _, f := range fields {
		v, present := values[f.Name]
		if present {
			matched++
		}
		if !f.Optional && strings.TrimSpace(v) == "" {
			return f.Name + " is required"
		}
	}
	if matched != len(values) {
		return "unrecognized field for " + name
	}
	if len(alternatives) > 0 {
		var choices []string
		for _, set := range alternatives {
			complete := true
			for _, field := range set {
				if strings.TrimSpace(values[field]) == "" {
					complete = false
					break
				}
			}
			if complete {
				return ""
			}
			choices = append(choices, strings.Join(set, " and "))
		}
		return "provide " + strings.Join(choices, " or ")
	}
	return ""
}

// acmeOwnConnections are the providers whose library opens its own connections, where the air-gap
// fence on Go's default transport does not hold them. Each names the field that holds the address it
// connects to; a public service has none.
var acmeOwnConnections = map[string]string{
	"alidns": "", "aliesa": "", "azuredns": "", "baiducloud": "", "huaweicloud": "", "lightsail": "",
	"route53": "", "selectelv2": "", "volcengine": "", "yandexcloud": "",
	"infoblox": "INFOBLOX_HOST", "rfc2136": rfc2136.EnvNameserver,
}

// ErrACMEAirgap is a DNS provider that air-gap mode does not reach.
var ErrACMEAirgap = errors.New("air-gap mode does not reach this DNS provider")

// acmeInsideFence refuses, in air-gap mode, a provider of acmeOwnConnections unless the address its
// fields name is one the fence allows.
func acmeInsideFence(name string, values map[string]string) error {
	field, own := acmeOwnConnections[name]
	if !own || !airgap.Active() {
		return nil
	}
	if field == "" {
		return ErrACMEAirgap
	}
	host := strings.TrimSpace(values[field])
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if airgap.CheckAddress(ctx, net.JoinHostPort(strings.Trim(host, "[]"), "443")) != nil {
		return ErrACMEAirgap
	}
	return nil
}

func BuildACMEDNSProvider(name string, values map[string]string) (challenge.Provider, error) {
	if problem := ACMEFieldProblem(name, values); problem != "" {
		return nil, errors.New(problem)
	}
	if err := acmeInsideFence(name, values); err != nil {
		return nil, err
	}
	if debug, _ := strconv.ParseBool(os.Getenv("LEGO_DEBUG_DNS_API_HTTP_CLIENT")); debug {
		return nil, errors.New("disable DNS HTTP debug logging before using stored credentials")
	}
	// A provider that reads its credentials only from the environment or a default chain is
	// built in the DNS-01 helper (acme_helper.go); the caller closes it (io.Closer) when done.
	if def, ok := acmeHelperCatalog[name]; ok {
		return startHelperProvider(name, def, values)
	}
	p, err := acmeCatalog[name].build(values)
	if err != nil {
		return nil, errors.New("could not configure the DNS provider; check its fields")
	}
	return p, nil
}

func acmeHTTPSEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("invalid DNS provider endpoint")
	}
	return u, nil
}

// An omitted TSIG pair requests unsigned updates. A partial pair must never
// fall through to an unsigned update. GSS credentials select GSS-TSIG.
func newRFC2136Provider(cfg *rfc2136.Config) (*rfc2136.DNSProvider, error) {
	if (cfg.TSIGKey == "") != (cfg.TSIGSecret == "") {
		return nil, errors.New("both TSIG key and secret are required")
	}
	if cfg.TSIGGSSUsername != "" || cfg.TSIGGSSRealm != "" || cfg.TSIGGSSPassword != "" {
		cfg.TSIGAlgorithm = "gss-tsig."
	}
	return rfc2136.NewDNSProviderConfig(cfg)
}

// JSON file fields carry their contents. Binary uploads use base64 so the API
// never accepts a filesystem path to open on behalf of a caller.
func acmeFileContents(value string) ([]byte, error) {
	if data, ok := strings.CutPrefix(value, "base64:"); ok {
		return base64.StdEncoding.DecodeString(data)
	}
	return []byte(value), nil
}

func newAzureDNSProvider(v map[string]string) (challenge.Provider, error) {
	cfg := azuredns.NewDefaultConfig()
	cfg.TenantID, cfg.ClientID = v[azuredns.EnvTenantID], v[azuredns.EnvClientID]
	cfg.SubscriptionID, cfg.ResourceGroup = v[azuredns.EnvSubscriptionID], v[azuredns.EnvResourceGroup]
	cfg.ZoneName = v[azuredns.EnvZoneName]
	if v["AZURE_CLIENT_CERTIFICATE_PATH"] == "" {
		cfg.AuthMethod = "env"
		cfg.ClientSecret = v[azuredns.EnvClientSecret]
		return azuredns.NewDNSProviderConfig(cfg)
	}
	raw, err := acmeFileContents(v["AZURE_CLIENT_CERTIFICATE_PATH"])
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	pass := []byte(v["AZURE_CLIENT_CERTIFICATE_PASSWORD"])
	defer clear(pass)
	certs, key, err := azidentity.ParseCertificates(raw, pass)
	if err != nil {
		return nil, err
	}
	credential, err := azidentity.NewClientCertificateCredential(cfg.TenantID, cfg.ClientID, certs, key,
		&azidentity.ClientCertificateCredentialOptions{ClientOptions: azcore.ClientOptions{Cloud: cfg.Environment}})
	if err != nil {
		return nil, err
	}
	cfg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	return azuredns.NewDNSProviderPublic(cfg, credential)
}
