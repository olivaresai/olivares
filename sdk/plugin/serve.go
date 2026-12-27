// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"encoding/json"
	"io"
	"os"
	"slices"

	goplugin "github.com/hashicorp/go-plugin"

	"github.com/olivaresai/olivares/sdk"
)

// Only the first-party candidate builder sets both values.
var candidateVersion, candidateCommit string

func answerCandidateVersion(args []string, output io.Writer, version, commit string) (bool, error) {
	if version == "" || commit == "" || !slices.Equal(args, []string{"version", "--output", "json"}) {
		return false, nil
	}
	err := json.NewEncoder(output).Encode(struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}{version, commit})
	return true, err
}

func serve(config *goplugin.ServeConfig) {
	handled, err := answerCandidateVersion(os.Args[1:], os.Stdout, candidateVersion, candidateCommit)
	if err != nil {
		os.Exit(1)
	}
	if handled {
		return
	}
	keepAirgap()
	goplugin.Serve(config)
}

// ServeSource runs c as a standalone plugin process over gRPC. A connector
// author's main is just:
//
//	func main() { plugin.ServeSource(myConnector{}) }
//
// It blocks, serving until the engine that launched it exits.
func ServeSource(c sdk.SourceConnector) {
	serve(&goplugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         goplugin.PluginSet{SourcePluginName: &SourcePlugin{Impl: c}},
		GRPCServer:      goplugin.DefaultGRPCServer,
	})
}

// ServeOutput runs c as a standalone output-connector plugin process over gRPC.
func ServeOutput(c sdk.OutputConnector) {
	serve(&goplugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         goplugin.PluginSet{OutputPluginName: &OutputPlugin{Impl: c}},
		GRPCServer:      goplugin.DefaultGRPCServer,
	})
}

// ServeContentSource runs c as a standalone content-source plugin process over
// gRPC.
func ServeContentSource(c sdk.ContentSource) {
	serve(&goplugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         goplugin.PluginSet{ContentSourcePluginName: &ContentSourcePlugin{Impl: c}},
		GRPCServer:      goplugin.DefaultGRPCServer,
	})
}

// SourcePluginMap is the host-side plugin set used to load a source-connector
// plugin (Impl nil: the host dispenses a client, it does not serve).
func SourcePluginMap() goplugin.PluginSet {
	return goplugin.PluginSet{SourcePluginName: &SourcePlugin{}}
}

// OutputPluginMap is the host-side plugin set used to load an output-connector
// plugin.
func OutputPluginMap() goplugin.PluginSet {
	return goplugin.PluginSet{OutputPluginName: &OutputPlugin{}}
}

// ContentSourcePluginMap is the host-side plugin set used to load a
// content-source plugin.
func ContentSourcePluginMap() goplugin.PluginSet {
	return goplugin.PluginSet{ContentSourcePluginName: &ContentSourcePlugin{}}
}
