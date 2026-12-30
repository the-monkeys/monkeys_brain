package consumer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	frn "github.com/the-monkeys/freerangenotify/sdk/go/freerangenotify"
	"github.com/the-monkeys/the_monkeys/constants"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_notification/internal/freerangenotify"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_notification/internal/models"
	"go.uber.org/zap"
)

func TestAccountDeliveryChannels(t *testing.T) {
	for _, tc := range []struct {
		name, action, method, inApp, secondChannel, secondTemplate string
	}{
		{"password login", constants.LOGIN_DETECTED, constants.AuthTheMonkeys, constants.FRNTplLoginDetectedInApp, "sse", constants.FRNTplLoginDetectedSSE},
		{"Google login", constants.LOGIN_DETECTED, constants.AuthGoogleOauth2, constants.FRNTplLoginDetectedInApp, "sse", constants.FRNTplLoginDetectedSSE},
		{"password change", constants.PASSWORD_CHANGED, "", constants.FRNTplPasswordChangedInApp, "email", constants.FRNTplPasswordChangedEmail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []frn.NotificationSendParams
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req frn.NotificationSendParams
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				sent = append(sent, req)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]string{"notification_id": "local"})
			}))
			log := zap.NewNop().Sugar()
			client := freerangenotify.NewClient(server.URL+"/v1", "local-only", log)
			handleUserAction(models.TheMonkeysMessage{Username: "reader", Action: tc.action, LoginMethod: tc.method}, log, client, nil, nil)
			server.Close()
			if len(sent) != 2 {
				t.Fatalf("expected in_app and %s only, got %d sends", tc.secondChannel, len(sent))
			}
			for i, want := range []struct{ channel, template string }{{"in_app", tc.inApp}, {tc.secondChannel, tc.secondTemplate}} {
				p := sent[i]
				if p.UserID != "reader" || p.Channel != want.channel || p.TemplateID != want.template || p.Category != constants.FRNCategorySecurity {
					t.Fatalf("unexpected delivery: %+v", p)
				}
				if tc.method != "" && p.Data["login_method"] != tc.method {
					t.Error("missing login method")
				}
			}
		})
	}
}
