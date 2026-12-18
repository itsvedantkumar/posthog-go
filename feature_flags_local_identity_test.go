package posthog

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// identityDefinitions builds a local-evaluation payload with one flag rolled
// out to everyone. id and version are written into the definition verbatim;
// "" leaves the field out.
func identityDefinitions(id, version string) string {
	fields := ""
	if id != "" {
		fields += `"id": ` + id + `, `
	}
	if version != "" {
		fields += `"version": ` + version + `, `
	}
	return fmt.Sprintf(`{"flags": [{%s"key": "local-flag", "active": true, "filters": {"groups": [{"properties": [], "rollout_percentage": 100}]}}]}`, fields)
}

// newIdentityDefinitionsServer serves the current value of definitions and
// fails the test on any remote /flags request.
func newIdentityDefinitionsServer(t *testing.T, definitions *atomic.Value) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveCaptureOK(w, r) {
			return
		}
		if strings.HasPrefix(r.URL.Path, "/flags/definitions") {
			w.Write([]byte(definitions.Load().(string)))
			return
		}
		t.Errorf("unexpected request to %s", r.URL.Path)
	}))
	t.Cleanup(server.Close)
	return server
}

func newIdentityClient(t *testing.T, definitions string) (Client, *eventCapture, *atomic.Value) {
	t.Helper()
	current := &atomic.Value{}
	current.Store(definitions)
	server := newIdentityDefinitionsServer(t, current)
	client, capture, _ := newEvalClient(t, server, func(c *Config) {
		c.PersonalApiKey = "personal-key"
	})
	waitForFlagDefinitions(t, client)
	return client, capture, current
}

func flagCalledEvent(t *testing.T, capture *eventCapture, count int) *CaptureInApi {
	t.Helper()
	events := waitForEventCount(capture, count, 5*time.Second)
	var last *CaptureInApi
	for i := range events {
		if events[i].Event == "$feature_flag_called" && events[i].Properties["$feature_flag"] == "local-flag" {
			last = &events[i]
		}
	}
	require.NotNil(t, last, "expected $feature_flag_called for local-flag")
	require.Equal(t, true, last.Properties["locally_evaluated"])
	return last
}

func TestLocallyEvaluatedFlagCalledEventReportsDefinitionIdentity(t *testing.T) {
	t.Parallel()
	reads := []struct {
		name string
		read func(Client) error
	}{
		{"GetFeatureFlag", func(c Client) error {
			_, err := c.GetFeatureFlag(FeatureFlagPayload{Key: "local-flag", DistinctId: "user-123"})
			return err
		}},
		{"IsFeatureEnabled", func(c Client) error {
			_, err := c.IsFeatureEnabled(FeatureFlagPayload{Key: "local-flag", DistinctId: "user-123"})
			return err
		}},
		{"GetFeatureFlagResult", func(c Client) error {
			_, err := c.GetFeatureFlagResult(FeatureFlagPayload{Key: "local-flag", DistinctId: "user-123"})
			return err
		}},
		{"GetFeatureFlagPayload", func(c Client) error {
			_, err := c.GetFeatureFlagPayload(FeatureFlagPayload{Key: "local-flag", DistinctId: "user-123"})
			return err
		}},
		{"EvaluateFlags snapshot", func(c Client) error {
			snap, err := c.EvaluateFlags(EvaluateFlagsPayload{DistinctId: "user-123"})
			if err != nil {
				return err
			}
			snap.IsEnabled("local-flag")
			return nil
		}},
	}
	for _, read := range reads {
		t.Run(read.name, func(t *testing.T) {
			t.Parallel()
			client, capture, _ := newIdentityClient(t, identityDefinitions("4211", "7"))
			require.NoError(t, read.read(client))

			event := flagCalledEvent(t, capture, 1)
			require.EqualValues(t, 4211, event.Properties["$feature_flag_id"])
			require.EqualValues(t, 7, event.Properties["$feature_flag_version"])
		})
	}
}

func TestLocallyEvaluatedFlagCalledEventOmitsIdentityItsDefinitionLacks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		id, version string
		wantID      interface{}
	}{
		{name: "no version", id: "4211", wantID: 4211},
		{name: "null version", id: "4211", version: "null", wantID: 4211},
		{name: "version that is not an integer", id: "4211", version: `"7"`, wantID: 4211},
		{name: "no id and no version"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			client, capture, _ := newIdentityClient(t, identityDefinitions(test.id, test.version))

			value, err := client.GetFeatureFlag(FeatureFlagPayload{Key: "local-flag", DistinctId: "user-123"})
			require.NoError(t, err)
			require.Equal(t, true, value)

			event := flagCalledEvent(t, capture, 1)
			require.NotContains(t, event.Properties, "$feature_flag_version")
			if test.wantID == nil {
				require.NotContains(t, event.Properties, "$feature_flag_id")
			} else {
				require.EqualValues(t, test.wantID, event.Properties["$feature_flag_id"])
			}
		})
	}
}

func TestFlagsSnapshotReportsTheDefinitionsItWasEvaluatedFrom(t *testing.T) {
	t.Parallel()
	client, capture, current := newIdentityClient(t, identityDefinitions("4211", "7"))

	snap, err := client.EvaluateFlags(EvaluateFlagsPayload{DistinctId: "user-123"})
	require.NoError(t, err)

	current.Store(identityDefinitions("4211", "8"))
	require.NoError(t, client.(FlagReloader).ReloadFeatureFlagsWithContext(context.Background()))

	snap.GetFlag("local-flag")
	event := flagCalledEvent(t, capture, 1)
	require.EqualValues(t, 7, event.Properties["$feature_flag_version"])

	_, err = client.GetFeatureFlag(FeatureFlagPayload{Key: "local-flag", DistinctId: "user-456"})
	require.NoError(t, err)
	event = flagCalledEvent(t, capture, 2)
	require.EqualValues(t, 8, event.Properties["$feature_flag_version"])
}
