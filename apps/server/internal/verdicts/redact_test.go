package verdicts

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRedactErrorContext(t *testing.T) {
	t.Run("nil and null return nil", func(t *testing.T) {
		for _, in := range []json.RawMessage{nil, {}, []byte("   "), []byte("null")} {
			got, err := RedactErrorContext(in)
			if err != nil {
				t.Fatalf("unexpected err for %q: %v", string(in), err)
			}
			if got != nil {
				t.Fatalf("got %s, want nil", string(got))
			}
		}
	})

	t.Run("rejects non-object and invalid JSON and oversize", func(t *testing.T) {
		if _, err := RedactErrorContext([]byte(`["not-an-object"]`)); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for array, got %v", err)
		}
		if _, err := RedactErrorContext([]byte(`{bad`)); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for invalid json, got %v", err)
		}
		if _, err := RedactErrorContext([]byte(`{"a":1}{"b":2}`)); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for trailing json, got %v", err)
		}
		oversize := []byte(`{"msg":"` + strings.Repeat("a", MaxErrorContextBytes) + `"}`)
		if _, err := RedactErrorContext(oversize); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for oversize payload, got %v", err)
		}
		oversizeSpaces := []byte(strings.Repeat(" ", MaxErrorContextBytes+1))
		if _, err := RedactErrorContext(oversizeSpaces); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for oversize whitespace payload, got %v", err)
		}
	})

	t.Run("redacts sensitive keys, tokens, URLs, emails, NULs while preserving safe fields", func(t *testing.T) {
		raw := json.RawMessage(`{
			"authorization": "Bearer super-secret-jwt",
			"x-api-key": "tsio_key_12345",
			"userEmail": "alice@example.com",
			"credentials": {"username": "bot", "pin": "9999"},
			"headers": {"Authorization": "Basic dXNlcjpwYXNz", "Content-Type": "application/json"},
			"input_tokens": 1200,
			"token_count": 42,
			"has_password": false,
			"message": "failed connecting to https://svc:topsecret@db.internal:5432/app and https://ci:s3cr3tpass@minio.local/bucket/file.png?X-Amz-Signature=deadbeef&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE",
			"stack": "Error at login\nBearer my.jwt.token\nghp_1234567890abcdef1234567890abcdef\ngithub_pat_1234567890_abcdef123456\nxoxb-123456789012-abcdef\nsk-ant-api03-abcdef1234567890\nAKIAIOSFODNN7EXAMPLE\neyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U\nclient_secret=verysecretvalue password=\"p@ss w0rd\" email=bob@corp.test\u0000",
			"logs": ["contact admin@mattermost.com", "safe log line: locator('[data-testid=send]') timed out"]
		}`)

		out, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}

		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("unmarshal redacted: %v", err)
		}

		mustNotContain := []string{
			"super-secret-jwt",
			"tsio_key_12345",
			"alice@example.com",
			"bob@corp.test",
			"admin@mattermost.com",
			"dXNlcjpwYXNz",
			"topsecret",
			"deadbeef",
			"AKIAIOSFODNN7EXAMPLE",
			"ghp_1234567890abcdef",
			"github_pat_1234567890",
			"xoxb-123456789012",
			"sk-ant-api03",
			"eyJhbGciOiJIUzI1NiJ9",
			"verysecretvalue",
			"p@ss w0rd",
			"9999",
			"bot",
			`\u0000`,
		}
		outStr := string(out)
		for _, secret := range mustNotContain {
			if strings.Contains(outStr, secret) {
				t.Errorf("redacted payload leaked %q: %s", secret, outStr)
			}
		}
		if stack, _ := got["stack"].(string); strings.Contains(stack, "\x00") {
			t.Errorf("decoded stack still contains NUL byte: %q", stack)
		}

		if got["authorization"] != redactedPlaceholder {
			t.Errorf("authorization = %v, want %s", got["authorization"], redactedPlaceholder)
		}
		if got["x-api-key"] != redactedPlaceholder {
			t.Errorf("x-api-key = %v, want %s", got["x-api-key"], redactedPlaceholder)
		}
		if got["userEmail"] != redactedPlaceholder {
			t.Errorf("userEmail = %v, want %s", got["userEmail"], redactedPlaceholder)
		}
		if got["input_tokens"] != float64(1200) {
			t.Errorf("input_tokens = %v, want 1200", got["input_tokens"])
		}
		if got["token_count"] != float64(42) {
			t.Errorf("token_count = %v, want 42", got["token_count"])
		}
		if got["has_password"] != false {
			t.Errorf("has_password = %v, want false", got["has_password"])
		}
		headers := got["headers"].(map[string]any)
		if headers["Content-Type"] != "application/json" {
			t.Errorf("headers.Content-Type = %v, want application/json", headers["Content-Type"])
		}
		if headers["Authorization"] != redactedPlaceholder {
			t.Errorf("headers.Authorization = %v, want %s", headers["Authorization"], redactedPlaceholder)
		}
		msg := got["message"].(string)
		if !strings.Contains(msg, "https://[REDACTED]@db.internal:5432/app") {
			t.Errorf("credentialed URL not redacted properly: %s", msg)
		}
		if !strings.Contains(msg, "https://[REDACTED]@minio.local/bucket/file.png?[REDACTED]") {
			t.Errorf("query string URL not redacted properly: %s", msg)
		}
		logs := got["logs"].([]any)
		if logs[1] != "safe log line: locator('[data-testid=send]') timed out" {
			t.Errorf("safe log modified: %v", logs[1])
		}
	})

	t.Run("redacts compound sensitive keys while preserving non-secret keys", func(t *testing.T) {
		raw := json.RawMessage(`{
			"Api_Key": "secret-api-key-1",
			"X-API-Key": "secret-x-api-key-2",
			"X-Admin-Key": "secret-admin-key-3",
			"Authorization": "opaque-auth-4",
			"openai_api_key": "raw-openai-secret-5",
			"openaiApiKey": "raw-openai-secret-6",
			"openaiAPIKey": "raw-openai-secret-6b",
			"aws_access_key": "raw-aws-secret-7",
			"ssh_private_key": "raw-ssh-secret-8",
			"signing_secret_key": "raw-signing-secret-9",
			"proxy_auth": "raw-proxy-auth-10",
			"x_custom_auth": "raw-custom-auth-11",
			"webhook_secret": "raw-webhook-secret-12",
			"custom_admin_key": "raw-admin-secret-13",
			"product_license_key": "raw-license-secret-14",
			"oauth_client_secret": "raw-client-secret-15",
			"test_key": "h:login",
			"object_key": "reports/1/a.json",
			"input_tokens": 1200,
			"token_count": 42,
			"has_password": false,
			"secret_version": 3,
			"auth_provider": "github"
		}`)

		out, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}

		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}

		redactedKeys := []string{
			"Api_Key", "X-API-Key", "X-Admin-Key", "Authorization",
			"openai_api_key", "openaiApiKey", "openaiAPIKey",
			"aws_access_key", "ssh_private_key", "signing_secret_key",
			"proxy_auth", "x_custom_auth", "webhook_secret",
			"custom_admin_key", "product_license_key", "oauth_client_secret",
		}
		for _, k := range redactedKeys {
			if got[k] != redactedPlaceholder {
				t.Errorf("%s = %v, want %s", k, got[k], redactedPlaceholder)
			}
		}

		if got["test_key"] != "h:login" {
			t.Errorf("test_key = %v, want h:login", got["test_key"])
		}
		if got["object_key"] != "reports/1/a.json" {
			t.Errorf("object_key = %v, want reports/1/a.json", got["object_key"])
		}
		if got["input_tokens"] != float64(1200) {
			t.Errorf("input_tokens = %v, want 1200", got["input_tokens"])
		}
		if got["token_count"] != float64(42) {
			t.Errorf("token_count = %v, want 42", got["token_count"])
		}
		if got["has_password"] != false {
			t.Errorf("has_password = %v, want false", got["has_password"])
		}
		if got["secret_version"] != float64(3) {
			t.Errorf("secret_version = %v, want 3", got["secret_version"])
		}
		if got["auth_provider"] != "github" {
			t.Errorf("auth_provider = %v, want github", got["auth_provider"])
		}
	})

	t.Run("redacts nested objects and arrays under sensitive keys while preserving numeric/bool metadata", func(t *testing.T) {
		raw := json.RawMessage(`{
			"auth": {"raw": "secret-in-auth-obj", "expires_in": 3600},
			"token": {"value": "secret-in-token-obj", "input_tokens": 1200, "token_count": 42, "has_password": false},
			"password": ["secret-in-password-arr", {"deep": "nested-pw-secret"}],
			"api_key": {"key": "secret-in-apikey-obj"},
			"authorization": ["raw-opaque-auth-in-arr"],
			"credentials": {"nested": {"deep": "secret-in-credentials"}},
			"auth_headers": {"X-Custom": "secret-in-auth-headers"},
			"openai_api_key": {"primary": "secret-nested-openai", "backup": ["secret-backup-openai"]}
		}`)

		out, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		outStr := string(out)
		for _, leak := range []string{
			"secret-in-auth-obj",
			"secret-in-token-obj",
			"secret-in-password-arr",
			"nested-pw-secret",
			"secret-in-apikey-obj",
			"raw-opaque-auth-in-arr",
			"secret-in-credentials",
			"secret-in-auth-headers",
			"secret-nested-openai",
			"secret-backup-openai",
		} {
			if strings.Contains(outStr, leak) {
				t.Errorf("nested sensitive value leaked %q: %s", leak, outStr)
			}
		}

		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}

		authObj := got["auth"].(map[string]any)
		if authObj["raw"] != redactedPlaceholder || authObj["expires_in"] != float64(3600) {
			t.Errorf("unexpected auth object: %v", authObj)
		}
		tokObj := got["token"].(map[string]any)
		if tokObj["value"] != redactedPlaceholder || tokObj["input_tokens"] != float64(1200) || tokObj["token_count"] != float64(42) || tokObj["has_password"] != false {
			t.Errorf("unexpected token object: %v", tokObj)
		}
		pwArr := got["password"].([]any)
		if pwArr[0] != redactedPlaceholder || pwArr[1].(map[string]any)["deep"] != redactedPlaceholder {
			t.Errorf("unexpected password array: %v", pwArr)
		}
		apiKeyObj := got["api_key"].(map[string]any)
		if apiKeyObj["key"] != redactedPlaceholder {
			t.Errorf("unexpected api_key object: %v", apiKeyObj)
		}
		authzArr := got["authorization"].([]any)
		if authzArr[0] != redactedPlaceholder {
			t.Errorf("unexpected authorization array: %v", authzArr)
		}
		openAI := got["openai_api_key"].(map[string]any)
		if openAI["primary"] != redactedPlaceholder || openAI["backup"].([]any)[0] != redactedPlaceholder {
			t.Errorf("unexpected openai_api_key object: %v", openAI)
		}
	})

	t.Run("redacts unescaped and backslash-escaped JSON credentials inside message and stack", func(t *testing.T) {
		raw := json.RawMessage(`{
			"has_password": false,
			"input_tokens": 1200,
			"message": "HTTP 401 body: {\"password\":\"hunter2\",\"api_key\":\"custom_secret_key\",\"client_secret\":\"s3cr3t\",\"my_secret\":\"p@ss\\\"w0rd\",\"auth_provider\":\"github\",\"status\":401}",
			"stack": "Error: upstream failed\nbody=\"{\\\"password\\\":\\\"esc_hunter2\\\",\\\"api_key\\\":\\\"esc_secret_key\\\",\\\"client_secret\\\":\\\"esc_s3cr3t\\\",\\\"token\\\":\\\"p@ss\\\\\\\"w0rd\\\",\\\"user\\\":\\\"alice\\\"}\""
		}`)

		out, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}

		outStr := string(out)
		for _, leak := range []string{
			"hunter2",
			"custom_secret_key",
			"s3cr3t",
			`p@ss\"w0rd`,
			"p@ss",
			"w0rd",
			"esc_hunter2",
			"esc_secret_key",
			"esc_s3cr3t",
		} {
			if strings.Contains(outStr, leak) {
				t.Errorf("redacted payload leaked %q: %s", leak, outStr)
			}
		}

		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got["has_password"] != false {
			t.Errorf("has_password = %v, want false", got["has_password"])
		}
		if got["input_tokens"] != float64(1200) {
			t.Errorf("input_tokens = %v, want 1200", got["input_tokens"])
		}

		msg := got["message"].(string)
		if !strings.Contains(msg, `"auth_provider":"github"`) || !strings.Contains(msg, `"status":401`) {
			t.Errorf("message dropped non-secret JSON fields: %s", msg)
		}
		if !strings.Contains(msg, `"password":[REDACTED]`) || !strings.Contains(msg, `"api_key":[REDACTED]`) || !strings.Contains(msg, `"client_secret":[REDACTED]`) {
			t.Errorf("message missing expected [REDACTED] markers: %s", msg)
		}

		stack := got["stack"].(string)
		if !strings.Contains(stack, `\"user\":\"alice\"`) {
			t.Errorf("stack dropped or over-redacted non-secret field: %s", stack)
		}
		if !strings.Contains(stack, `\"password\":[REDACTED]`) || !strings.Contains(stack, `\"api_key\":[REDACTED]`) || !strings.Contains(stack, `\"client_secret\":[REDACTED]`) {
			t.Errorf("stack missing expected [REDACTED] markers: %s", stack)
		}
	})
}

func TestRedactString_NULAndInvalidUTF8Boundaries(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{
			name:      "bearer after invalid utf8 and nul",
			in:        "ok\xff\xfe\x00Bearer secret123",
			forbidden: []string{"secret123", "\x00"},
		},
		{
			name:      "github token after nul",
			in:        "ok\x00ghp_1234567890abcdef1234567890abcdef",
			forbidden: []string{"ghp_1234567890abcdef", "\x00"},
		},
		{
			name:      "jwt after invalid utf8",
			in:        "ok\xffeyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
			forbidden: []string{"eyJhbGciOiJIUzI1NiJ9", "dozjgNryP4J3jVmNHl0w5N"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactString(tc.in)
			if !utf8.ValidString(got) {
				t.Fatalf("RedactString produced invalid UTF-8: %q", got)
			}
			for _, f := range tc.forbidden {
				if strings.Contains(got, f) {
					t.Errorf("RedactString leaked %q in %q", f, got)
				}
			}
			if !strings.Contains(got, redactedPlaceholder) {
				t.Errorf("RedactString did not redact %q: got %q", tc.in, got)
			}
		})
	}
}

func TestRedactString_MultiEscapedAndBoundaryCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "doubly-escaped JSON",
			in:   `{\\"password\\":\\"secret\\",\\"user\\":\\"bob\\"}`,
			want: `{\\"password\\":[REDACTED],\\"user\\":\\"bob\\"}`,
		},
		{
			name: "triply-escaped JSON",
			in:   `{\\\"password\\\":\\\"secret\\\",\\\"user\\\":\\\"bob\\\"}`,
			want: `{\\\"password\\\":[REDACTED],\\\"user\\\":\\\"bob\\\"}`,
		},
		{
			name: "doubly-escaped Bearer token",
			in:   `{\\"authorization\\":\\"Bearer tok123\\",\\"user\\":\\"alice\\"}`,
			want: `{\\"authorization\\":[REDACTED],\\"user\\":\\"alice\\"}`,
		},
		{
			name: "unescaped JSON trailing backslash preserves delimiter",
			in:   `{"password":"p@ss\\","user":"bob"}`,
			want: `{"password":[REDACTED],"user":"bob"}`,
		},
		{
			name: "escaped JSON trailing backslash preserves delimiter",
			in:   `{\"password\":\"p@ss\\\\\",\"user\":\"bob\"}`,
			want: `{\"password\":[REDACTED],\"user\":\"bob\"}`,
		},
		{
			name: "escaped JSON interior escaped quote",
			in:   `{\"password\":\"p@ss\\\"w0rd\",\"user\":\"bob\"}`,
			want: `{\"password\":[REDACTED],\"user\":\"bob\"}`,
		},
		{
			name: "escaped JSON backslash plus interior escaped quote",
			in:   `{\"password\":\"p@ss\\\\\\\"w0rd\",\"user\":\"bob\"}`,
			want: `{\"password\":[REDACTED],\"user\":\"bob\"}`,
		},
		{
			name: "non-secret JSON booleans and null preserved in string",
			in:   `{"has_password": false, "has_token": true, "password": null, "input_tokens": 1200, "secret_count": 3, "password_required": true}`,
			want: `{"has_password": false, "has_token": true, "password": null, "input_tokens": 1200, "secret_count": 3, "password_required": true}`,
		},
		{
			name: "boolean preserved while sibling secret redacted",
			in:   `{"has_password": false, "password": "secret"}`,
			want: `{"has_password": false, "password": [REDACTED]}`,
		},
		{
			name: "escaped boolean preserved while sibling secret redacted",
			in:   `{\"has_password\":false,\"password\":\"secret\"}`,
			want: `{\"has_password\":false,\"password\":[REDACTED]}`,
		},
		{
			name: "unquoted numeric secrets still redacted",
			in:   `password=123456 api_key=999`,
			want: `password=[REDACTED] api_key=[REDACTED]`,
		},
		{
			name: "quoted literal false still redacted",
			in:   `{"password": "false"}`,
			want: `{"password": [REDACTED]}`,
		},
		{
			name: "unclosed escaped quote redacts truncated secret",
			in:   `password=\"unclosed`,
			want: `password=[REDACTED]`,
		},
		{
			name: "unclosed escaped quote stops at newline",
			in:   "password=\\\"unclosed\nuser=bob",
			want: "password=[REDACTED]\nuser=bob",
		},
		{
			name: "truncated unclosed JSON secret redacts",
			in:   `{"password":"my_secret`,
			want: `{"password":[REDACTED]`,
		},
		{
			name: "unclosed escaped quote inside JSON string preserves sibling field",
			in:   `{"msg": "password=\"unclosed", "other": "safe"}`,
			want: `{"msg": "password=[REDACTED]", "other": "safe"}`,
		},
		{
			name: "authorization bearer with unclosed quote stops at newline",
			in:   "authorization: Bearer \"unclosed\nuser=bob",
			want: "authorization: [REDACTED]\nuser=bob",
		},
		{
			name: "credentialed URL with @ in password redacts full userinfo",
			in:   `https://user:p@ssword@localhost:5432/app`,
			want: `https://[REDACTED]@localhost:5432/app`,
		},
		{
			name: "credentialed URL with multiple @ and query does not bridge to next URL",
			in:   `https://user:p@ss@word@db.internal:5432/app?token=abc and https://host2.local/ok?x=1`,
			want: `https://[REDACTED]@db.internal:5432/app?[REDACTED] and https://host2.local/ok?[REDACTED]`,
		},
		{
			name: "URL query containing email redacts query without false userinfo match",
			in:   `https://host.com:8080?email=alice@example.com`,
			want: `https://host.com:8080?[REDACTED]`,
		},
		{
			name: "unquoted bearer with non-base64 suffix does not leak",
			in:   `authorization=Bearer tok$supersecret user=bob`,
			want: `authorization=[REDACTED] user=bob`,
		},
		{
			name: "unquoted github token with suffix does not leak",
			in:   `api_key=ghp_1234567890123456$tailsecret user=bob`,
			want: `api_key=[REDACTED] user=bob`,
		},
		{
			name: "unquoted bearer followed by sibling credential has no stray bracket",
			in:   `authorization=Bearer tok123 api_key=k1`,
			want: `authorization=[REDACTED] api_key=[REDACTED]`,
		},
		{
			name: "unquoted credentialed URL under sensitive key redacts full URL",
			in:   `password=https://alice:secret@example.com/internal/path user=bob`,
			want: `password=[REDACTED] user=bob`,
		},
		{
			name: "standalone closing bracket still terminates unquoted value",
			in:   `[api_key=k1]`,
			want: `[api_key=[REDACTED]]`,
		},
		{
			name: "quoted basic auth token does not leak",
			in:   `authorization: Basic "tok123", user: bob`,
			want: `authorization: [REDACTED], user: bob`,
		},
		{
			name: "unquoted basic auth with non-base64 dollar suffix does not leak",
			in:   `authorization=Basic tok$supersecret user=bob`,
			want: `authorization=[REDACTED] user=bob`,
		},
		{
			name: "unquoted basic auth with colon credential does not leak",
			in:   `authorization=Basic alice:secret user=bob`,
			want: `authorization=[REDACTED] user=bob`,
		},
		{
			name: "unquoted basic auth base64 token collapses to single placeholder",
			in:   `authorization=Basic dXNlcjpwYXNz user=bob`,
			want: `authorization=[REDACTED] user=bob`,
		},
		{
			name: "ApiKey authorization scheme is redacted case-insensitively and keeps following lines",
			in:   "Authorization: ApiKey aWQ6b3BhcXVlLXNlY3JldA==\nuser=bob\nauthorization=apikey opaque123 user=bob",
			want: "Authorization: [REDACTED]\nuser=bob\nauthorization=[REDACTED] user=bob",
		},
		{
			name: "JSON basic auth header collapses to single placeholder",
			in:   `{"authorization":"Basic dXNlcjpwYXNz","ok":true}`,
			want: `{"authorization":[REDACTED],"ok":true}`,
		},
		{
			name: "literal password basic with trailing space does not leak",
			in:   `password=basic `,
			want: `password=[REDACTED] `,
		},
		{
			name: "literal password basic before space and comma does not leak",
			in:   `password=basic , user=bob`,
			want: `password=[REDACTED] , user=bob`,
		},
		{
			name: "literal password basic before tab and comma does not leak",
			in:   "password=basic\t, user=bob",
			want: "password=[REDACTED]\t, user=bob",
		},
		{
			name: "literal password basic preserves sibling user field",
			in:   `password=basic user=bob`,
			want: `password=[REDACTED] user=bob`,
		},
		{
			name: "literal password basic preserves newline sibling field",
			in:   "password=basic\nuser=bob",
			want: "password=[REDACTED]\nuser=bob",
		},
		{
			name: "literal password basic preserves trailing boolean or null",
			in:   `password=basic false true null`,
			want: `password=[REDACTED] false true null`,
		},
		{
			name: "authorization basic with trailing space falls back to redacting scheme",
			in:   `authorization=Basic `,
			want: `authorization=[REDACTED] `,
		},
		{
			name: "authorization basic tab-separated escaped quote does not leak",
			in:   "authorization: basic\t\\\"tok123\\\", user: bob",
			want: "authorization: [REDACTED], user: bob",
		},
		{
			name: "non-secret auth_mode basic preserves sibling key-value pairs",
			in:   `auth_mode=basic user=bob password=secret`,
			want: `auth_mode=basic user=bob password=[REDACTED]`,
		},
		{
			name: "standalone basic auth with base64 padding still redacts",
			in:   `header Basic dXNlcjpwYXNz== ok`,
			want: `header Basic [REDACTED] ok`,
		},
		{
			name: "token bearer with sibling user field",
			in:   `token=Bearer tok123456 user=bob`,
			want: `token=[REDACTED] user=bob`,
		},
		{
			name: "secret basic with sibling user field",
			in:   `secret=Basic dXNlcjpwYXNz user=bob`,
			want: `secret=[REDACTED] user=bob`,
		},
		{
			name: "secret basic with double base64 padding and sibling user field",
			in:   `secret=Basic dXNlcjpwYXNz== user=bob`,
			want: `secret=[REDACTED] user=bob`,
		},
		{
			name: "token bearer before sibling key-value",
			in:   `token=Bearer user=bob`,
			want: `token=[REDACTED] user=bob`,
		},
		{
			name: "authorization basic before sibling key-value",
			in:   `authorization=Basic user=bob`,
			want: `authorization=[REDACTED] user=bob`,
		},
		{
			name: "secret basic before quoted sibling key-value",
			in:   `secret=basic user="bob"`,
			want: `secret=[REDACTED] user="bob"`,
		},
		{
			name: "token bearer before sibling sensitive key-value",
			in:   `token=Bearer password=secret user=bob`,
			want: `token=[REDACTED] password=[REDACTED] user=bob`,
		},
		{
			name: "token bearer before colon sibling key-value",
			in:   `token=Bearer user: bob`,
			want: `token=[REDACTED] user: bob`,
		},
		{
			name: "password basic does not consume trailing non-kv token",
			in:   `password=basic tok123456`,
			want: `password=[REDACTED] tok123456`,
		},
		{
			name: "JSON token with bearer scheme",
			in:   `{"token":"Bearer tok123"}`,
			want: `{"token":[REDACTED]}`,
		},
		{
			name: "JSON password with literal basic value",
			in:   `{"password":"basic"}`,
			want: `{"password":[REDACTED]}`,
		},
		{
			name: "quoted log header with padded basic token",
			in:   `header="Basic dXNlcjpwYXNz=" ok`,
			want: `header="Basic [REDACTED]" ok`,
		},
		{
			name: "quoted log header with standalone apikey token",
			in:   `header="ApiKey aWQ6c2VjcmV0" ok`,
			want: `header="ApiKey [REDACTED]" ok`,
		},
		{
			name: "parentheses in a URL path do not stop query redaction",
			in:   `https://ci.example/artifacts/failure(1).png?X-Amz-Signature=opaque done`,
			want: `https://ci.example/artifacts/failure(1).png?[REDACTED] done`,
		},
		{
			name: "parentheses in a postgres URL path do not stop query redaction",
			in:   `postgres://db.internal/app(1)?sslkey=opaque done`,
			want: `postgres://db.internal/app(1)?[REDACTED] done`,
		},
		{
			name: "brackets in a URL path do not stop query redaction",
			in:   `https://ci.example/a/login[chromium].png?X-Amz-Signature=opaque done`,
			want: `https://ci.example/a/login[chromium].png?[REDACTED] done`,
		},
		{
			name: "apostrophe inside a URL path does not stop query redaction",
			in:   `https://ci.example/a/it's.png?X-Amz-Signature=opaque done`,
			want: `https://ci.example/a/it's.png?[REDACTED] done`,
		},
		{
			name: "quoted words inside a URL path do not stop query redaction",
			in:   `https://ci.example/a/'Save'%20button.png?sig=opaque and https://ci.example/a'.png?sig=opaque done`,
			want: `https://ci.example/a/'Save'%20button.png?[REDACTED] and https://ci.example/a'.png?[REDACTED] done`,
		},
		{
			name: "apostrophes before closing punctuation in a URL path do not stop query redaction",
			in:   `https://ci.example/getByText('Save').png?sig=opaque https://ci.example/it'?sig=opaque postgres://db/a''b?sig=opaque done`,
			want: `https://ci.example/getByText('Save').png?[REDACTED] https://ci.example/it'?[REDACTED] postgres://db/a''b?[REDACTED] done`,
		},
		{
			name: "quote around an earlier URL does not cut the query of the next one",
			in:   `'https://a.example/x',https://b.example/y?sig=opa'que done`,
			want: `'https://a.example/x',https://b.example/y?[REDACTED] done`,
		},
		{
			name: "quote opened by the next URL still closes its query",
			in:   `https://a.example/x,'https://b.example/y?sig=opaque',ok`,
			want: `https://a.example/x,'https://b.example/y?[REDACTED]',ok`,
		},
		{
			name: "closing single quote still ends a URL without a query",
			in:   `['https://a.example/x','https://b.example/y'] why? sig=1`,
			want: `['https://a.example/x','https://b.example/y'] why? sig=1`,
		},
		{
			name: "brackets in a postgres URL path do not stop query redaction",
			in:   `postgres://[::1]:5432/app[main]?sslkey=opaque done`,
			want: `postgres://[::1]:5432/app[main]?[REDACTED] done`,
		},
		{
			name: "parentheses around adjacent URLs stay outside both queries",
			in:   `(https://a.example/x(1)?sig=opaque),(https://b.example/y?sig=opaque)`,
			want: `(https://a.example/x(1)?[REDACTED]),(https://b.example/y?[REDACTED])`,
		},
		{
			name: "double-quoted lowercase apikey credential is redacted",
			in:   `header="apikey aWQ6c2VjcmV0"`,
			want: `header="apikey [REDACTED]"`,
		},
		{
			name: "single-quoted lowercase apikey credential after colon is redacted",
			in:   `header: 'apikey aWQ6c2VjcmV0'`,
			want: `header: 'apikey [REDACTED]'`,
		},
		{
			name: "JSON string lowercase apikey credential is redacted",
			in:   `{"header":"apikey aWQ6c2VjcmV0"}`,
			want: `{"header":"apikey [REDACTED]"}`,
		},
		{
			name: "quoted apikey config value keeps the next word",
			in:   `auth_mode="apikey" request completed`,
			want: `auth_mode="apikey" request completed`,
		},
		{
			name: "text attached after a backtick-delimited value is redacted",
			in:   "password=`alpha`omega next=1",
			want: "password=[REDACTED] next=1",
		},
		{
			name: "spaced table cells after a backtick-delimited value stay",
			in:   "| token=`abc` | linux | failed |",
			want: "| token=[REDACTED] | linux | failed |",
		},
		{
			name: "pipe or backslash attached to a backtick value is redacted",
			in:   "password=`abc`|tail-secret password=`abc`\\tail-secret done",
			want: "password=[REDACTED] password=[REDACTED] done",
		},
		{
			name: "backtick opened inside a bracketed value does not end the text attached to it",
			in:   "password=[abc`def]`tail-secret next=1",
			want: "password=[REDACTED] next=1",
		},
		{
			name: "earlier quoted credential inside a multiline backtick value is redacted to its end",
			in:   "password=`x\nsecret=\"abc token=y` exposed-secret\" keep",
			want: "password=[REDACTED] keep",
		},
		{
			name: "earlier quoted credential inside a backtick value is redacted to its end",
			in:   "password=`x secret=\"abc token=y` exposed-secret\" keep",
			want: "password=[REDACTED] keep",
		},
		{
			name: "digest credentials after an earlier value inside a redacted span are redacted",
			in:   "password=`x token=1 cookie=a Digest username=\"bob\", response=\"SEC\" keep",
			want: "password=[REDACTED]",
		},
		{
			name: "cookie with a quoted value crossing a line end inside a redacted span is redacted",
			in:   "password=`x token=1\nfoo cookie=\"a\nSEC\" tail` keep",
			want: "password=[REDACTED] keep",
		},
		{
			name: "cookie keys inside a redacted span are scanned even when an earlier value covers them",
			in:   " ,password=Cookie: `={Cookie: ,SECCookie: abpassword=`secret=,SEC\\\"`",
			want: " ,password=[REDACTED]",
		},
		{
			name: "cookie and scheme words after a quoted value inside a redacted span are scanned",
			in:   "\r\n`=token=cookie=\"cookie=token=\"Basic ab\\\"SEC}",
			want: "\r\n`=token=[REDACTED]",
		},
		{
			name: "quoted cookie pairs inside a redacted span pair the same way for every key",
			in:   "set-cookie= cookie=a=\"cookie=a=set-cookie=\"';a=b\\\";SEC]Digest ",
			want: "set-cookie= [REDACTED]",
		},
		{
			name: "backtick opened in the outer value does not end text attached to a nested credential",
			in:   "token=a`password=[x y]`tail-secret keep",
			want: "token=[REDACTED] keep",
		},
		{
			name: "backtick opened in a cookie does not end text attached to the credential after it",
			in:   "cookie=a`b; password: [x y]`tail-secret keep",
			want: "cookie=[REDACTED] keep",
		},
		{
			name: "backtick opened before a bracketed credential still closes the code span",
			in:   "see `password=[abc]tail` and keep this",
			want: "see `password=[REDACTED]` and keep this",
		},
		{
			name: "text attached after a double-backtick value is redacted",
			in:   "token=``al`pha``omega, next",
			want: "token=[REDACTED], next",
		},
		{
			name: "spaced text and closing punctuation after a backtick-delimited value stay",
			in:   "**password=`alpha`** then (token=`beta`) omega",
			want: "**password=[REDACTED]** then (token=[REDACTED]) omega",
		},
		{
			name: "lowercase apikey config value keeps the next word",
			in:   `auth_mode=apikey request completed`,
			want: `auth_mode=apikey request completed`,
		},
		{
			name: "free text lowercase apikey scheme is redacted",
			in:   `request used apikey q7P9x2Lm8N4v6Z1r`,
			want: `request used apikey [REDACTED]`,
		},
		{
			name: "free text apikey followed by an email is fully redacted",
			in:   `apikey bob@example.com`,
			want: `apikey [REDACTED]`,
		},
		{
			name: "free text uppercase APIKEY scheme is redacted",
			in:   `request used APIKEY q7P9x2Lm8N4v6Z1r`,
			want: `request used APIKEY [REDACTED]`,
		},
		{
			name: "apikey config value after equals keeps the next word",
			in:   `auth_mode=apikey q7P9x2Lm8N4v6Z1r`,
			want: `auth_mode=apikey q7P9x2Lm8N4v6Z1r`,
		},
		{
			name: "apikey config value after colon keeps the next word",
			in:   `auth_mode: apikey q7P9x2Lm8N4v6Z1r`,
			want: `auth_mode: apikey q7P9x2Lm8N4v6Z1r`,
		},
		{
			name: "apikey config value before Bearer still redacts the Bearer token",
			in:   `auth_mode=apikey Bearer q7P9x2Lm8N4v6Z1r`,
			want: `auth_mode=apikey Bearer [REDACTED]`,
		},
		{
			name: "apikey config value with colon before Basic still redacts the Basic token",
			in:   `mode: apikey Basic q7P9x2Lm8N4v6Z1r`,
			want: `mode: apikey Basic [REDACTED]`,
		},
		{
			name: "free text apikey before Bearer still redacts the Bearer token",
			in:   `request used apikey Bearer q7P9x2Lm8N4v6Z1r`,
			want: `request used apikey Bearer [REDACTED]`,
		},
		{
			name: "scheme word ending a URL query before another scheme still redacts the token",
			in:   `https://h.example/login?next=/Basic Bearer q7P9x2Lm8N4v6Z1r`,
			want: `https://h.example/login?[REDACTED] Bearer [REDACTED]`,
		},
		{
			name: "leading apikey before Basic still redacts the Basic token",
			in:   `apikey Basic q7P9x2Lm8N4v6Z1r`,
			want: `apikey Basic [REDACTED]`,
		},
		{
			name: "standalone apikey before double-quoted sibling",
			in:   `auth_mode=apikey user="bob"`,
			want: `auth_mode=apikey user="bob"`,
		},
		{
			name: "standalone basic across newline does not cross into sibling key-value",
			in:   "auth_mode=basic\nuser=bob",
			want: "auth_mode=basic\nuser=bob",
		},
		{
			name: "standalone basic before double-quoted sibling",
			in:   `auth_mode=basic user="bob"`,
			want: `auth_mode=basic user="bob"`,
		},
		{
			name: "standalone basic before escaped-quoted sibling",
			in:   `auth_mode=basic user=\"bob\"`,
			want: `auth_mode=basic user=\"bob\"`,
		},
		{
			name: "standalone basic before colon sibling",
			in:   `auth_mode=basic user: bob`,
			want: `auth_mode=basic user: bob`,
		},
		{
			name: "standalone basic before colon authorization sibling",
			in:   `auth_mode=basic authorization: Bearer tok123`,
			want: `auth_mode=basic authorization: [REDACTED]`,
		},
		{
			name: "JSON msg with authorization basic padded token and sibling",
			in:   `{"msg": "authorization=Basic dXNlcjpwYXM=", "user": "bob"}`,
			want: `{"msg": "authorization=[REDACTED]", "user": "bob"}`,
		},
		{
			name: "standalone basic token",
			in:   `Basic dXNlcjpwYXNz`,
			want: `Basic [REDACTED]`,
		},
		{
			name: "quoted basic padded token followed by concatenated quoted literal",
			in:   `"Basic YWI="+"foo"`,
			want: `"Basic [REDACTED]"+"foo"`,
		},
		{
			name: "JSON msg with non-secret auth_mode=basic and quoted user preserves values",
			in:   `{"msg": "auth_mode=basic user=\"bob\"", "other": "\"foo\""}`,
			want: `{"msg": "auth_mode=basic user=\"bob\"", "other": "\"foo\""}`,
		},
		{
			name: "unclosed deeply escaped quote preserves shallower closing backslash",
			in:   `{"msg":"{\"k\":\"password=\\\"unclosed\"}"}`,
			want: `{"msg":"{\"k\":\"password=[REDACTED]\"}"}`,
		},
		{
			name: "port URL followed by comma and email does not bridge credURLRE",
			in:   `https://api.example.com:8443,owner=alice@example.com`,
			want: `https://api.example.com:8443,owner=[REDACTED]`,
		},
		{
			name: "portless host URL followed by comma or paren and email does not bridge",
			in:   `https://foo.com,email=alice@example.com and (https://foo.com),email=bob@example.com`,
			want: `https://foo.com,email=[REDACTED] and (https://foo.com),email=[REDACTED]`,
		},
		{
			name: "URL with userinfo without password separator is redacted",
			in:   `https://deploy-token@gitlab/path`,
			want: `https://[REDACTED]@gitlab/path`,
		},
		{
			name: "unquoted Cookie header redacts all semicolon-separated pairs",
			in:   `Cookie: theme=dark; sid=secret123`,
			want: `Cookie: [REDACTED]`,
		},
		{
			name: "unquoted Set-Cookie header redacts cookie and attributes",
			in:   `Set-Cookie: sid=secret123; Path=/; HttpOnly`,
			want: `Set-Cookie: [REDACTED]`,
		},
		{
			name: "unquoted Cookie header stops at newline and preserves sibling field",
			in:   "Cookie: theme=dark; sid=secret123\nuser=bob",
			want: "Cookie: [REDACTED]\nuser=bob",
		},
		{
			name: "unquoted Cookie header inside JSON string stops at closing quote",
			in:   `{"msg": "Cookie: theme=dark; sid=secret123", "user": "bob"}`,
			want: `{"msg": "Cookie: [REDACTED]", "user": "bob"}`,
		},
		{
			name: "quoted Set-Cookie header redacts quoted value and attributes",
			in:   `Set-Cookie: session="abcdef123456"; Path=/; HttpOnly`,
			want: `Set-Cookie: [REDACTED]`,
		},
		{
			name: "quoted Cookie header redacts multiple quoted pairs",
			in:   `Cookie: a="secret1"; b="secret2"`,
			want: `Cookie: [REDACTED]`,
		},
		{
			name: "escaped quoted Set-Cookie inside JSON string preserves outer JSON",
			in:   `{"msg": "Set-Cookie: session=\"abcdef123456\"; Path=/", "user": "bob"}`,
			want: `{"msg": "Set-Cookie: [REDACTED]", "user": "bob"}`,
		},
		{
			name: "unclosed quoted Set-Cookie stops at newline",
			in:   "Set-Cookie: session=\"unclosed\nuser=bob",
			want: "Set-Cookie: [REDACTED]\nuser=bob",
		},
		{
			name: "X-Admin-Key and admin_key in plain text are redacted while test_key and object_key remain",
			in:   `X-Admin-Key: secret-admin-val admin_key=another-secret test_key=foo object_key=bar`,
			want: `X-Admin-Key: [REDACTED] admin_key=[REDACTED] test_key=foo object_key=bar`,
		},
		{
			name: "postgresql URI query string with apostrophe is redacted as a whole",
			in:   `postgresql://h/db?sslpassword=ab'cd&sslmode=require`,
			want: `postgresql://h/db?[REDACTED]`,
		},
		{
			name: "postgres URI query string stops at comma and semicolon",
			in:   `postgres://user:pa,ss@localhost:5432/db?sslpassword=ab'cd, next=ok; other=1`,
			want: `postgres://[REDACTED]@localhost:5432/db?[REDACTED], next=ok; other=1`,
		},
		{
			name: "postgres URL password containing comma is redacted",
			in:   `postgres://user:pa,ss@localhost:5432/db`,
			want: `postgres://[REDACTED]@localhost:5432/db`,
		},
		{
			name: "postgres credentialed URL followed by comma email does not bridge across =",
			in:   `postgres://user:pass@localhost:5432,email=a@b.com`,
			want: `postgres://[REDACTED]@localhost:5432,email=[REDACTED]`,
		},
		{
			name: "comma-separated URLs redact only credentialed URL",
			in:   `https://foo.com,https://user:pass@bar.com/path`,
			want: `https://foo.com,https://[REDACTED]@bar.com/path`,
		},
		{
			name: "URL userinfo containing semicolon is redacted",
			in:   `postgres://user:pa;ss@localhost:5432/db`,
			want: `postgres://[REDACTED]@localhost:5432/db`,
		},
		{
			name: "URL userinfo containing comma and semicolon is redacted",
			in:   `https://user:pa,s;s@localhost:5432/db`,
			want: `https://[REDACTED]@localhost:5432/db`,
		},
		{
			name: "credentialed URL followed by semicolon and email does not bridge across =",
			in:   `https://user:pass@host.com;owner=a@b.com`,
			want: `https://[REDACTED]@host.com;owner=[REDACTED]`,
		},
		{
			name: "embedded JSON sensitive object value is redacted while sibling preserved",
			in:   `{"authorization":{"value":"sample-value"},"user":"bob"}`,
			want: `{"authorization":[REDACTED],"user":"bob"}`,
		},
		{
			name: "embedded JSON sensitive array value is redacted while sibling preserved",
			in:   `{"password":["secret-1","secret-2"],"user":"bob"}`,
			want: `{"password":[REDACTED],"user":"bob"}`,
		},
		{
			name: "escaped embedded JSON sensitive object inside msg is redacted",
			in:   `{"msg":"{\"authorization\":{\"value\":\"sample-value\"},\"user\":\"bob\"}","other":"safe"}`,
			want: `{"msg":"{\"authorization\":[REDACTED],\"user\":\"bob\"}","other":"safe"}`,
		},
		{
			name: "unclosed bracket inside JSON string does not bridge into sibling field",
			in:   `{"msg":"password=[abc","arr":"]"}`,
			want: `{"msg":"password=[REDACTED]","arr":"]"}`,
		},
		{
			name: "IPv6 HTTP URL query string is redacted",
			in:   `http://[::1]:8080/path?token=secret`,
			want: `http://[::1]:8080/path?[REDACTED]`,
		},
		{
			name: "IPv6 credentialed HTTPS URL with query string redacts both userinfo and query",
			in:   `https://user:pass@[2001:db8::1]:8443/path?token=secret`,
			want: `https://[REDACTED]@[2001:db8::1]:8443/path?[REDACTED]`,
		},
		{
			name: "IPv6 postgres URL query stops at comma",
			in:   `postgres://user:pass@[::1]:5432/db?sslpassword=secret, next=ok`,
			want: `postgres://[REDACTED]@[::1]:5432/db?[REDACTED], next=ok`,
		},
		{
			name: "IPv6 zone ID URL query string is redacted",
			in:   `http://[fe80::1%25eth0]:8080/path?token=secret`,
			want: `http://[fe80::1%25eth0]:8080/path?[REDACTED]`,
		},
		{
			name: "bracketed non-IPv6 URL does not bridge to later query",
			in:   `[https://example.com] see ?other=1`,
			want: `[https://example.com] see ?other=1`,
		},
		{
			name: "embedded JSON sensitive containers unescaped are redacted while metadata preserved",
			in:   `err: {"credentials":{"pin":123456,"user":"bob"},"auth_headers":{"X-Custom":"tok"},"secrets":{"k":99},"cookies":{"sid":"abc"},"has_password":false,"has_token":true,"input_tokens":1200,"secret_count":3,"auth_provider":"github","other":"safe"}`,
			want: `err: {"credentials":[REDACTED],"auth_headers":[REDACTED],"secrets":[REDACTED],"cookies":[REDACTED],"has_password":false,"has_token":true,"input_tokens":1200,"secret_count":3,"auth_provider":"github","other":"safe"}`,
		},
		{
			name: "embedded JSON sensitive containers backslash-escaped are redacted while metadata preserved",
			in:   `{\"credentials\":{\"pin\":123456},\"auth_headers\":{\"X-Custom\":\"tok\"},\"secrets\":{\"k\":99},\"cookies\":{\"sid\":\"abc\"},\"has_password\":false,\"has_token\":true,\"input_tokens\":1200,\"secret_count\":3,\"auth_provider\":\"github\",\"user\":\"bob\"}`,
			want: `{\"credentials\":[REDACTED],\"auth_headers\":[REDACTED],\"secrets\":[REDACTED],\"cookies\":[REDACTED],\"has_password\":false,\"has_token\":true,\"input_tokens\":1200,\"secret_count\":3,\"auth_provider\":\"github\",\"user\":\"bob\"}`,
		},
		{
			name: "embedded JSON auth container is redacted while auth_provider is preserved",
			in:   `{"auth":{"pin":123456},"auth_provider":"github"}`,
			want: `{"auth":[REDACTED],"auth_provider":"github"}`,
		},
		{
			name: "cookie values containing ampersand are redacted completely",
			in:   `Cookie: sid=abc&def=123; Path=/` + "\n" + `Set-Cookie: sess=tok&extra; HttpOnly`,
			want: `Cookie: [REDACTED]` + "\n" + `Set-Cookie: [REDACTED]`,
		},
		{
			name: "URL credentials containing semicolon and equals are redacted",
			in:   `https://user:pa;ss=1@host.com/path`,
			want: `https://[REDACTED]@host.com/path`,
		},
		{
			name: "unquoted URL query with apostrophe and quoted URL query with sibling field",
			in:   `unquoted https://host.com/search?q=it's&token=secret vs 'https://host.com/q?a=1' token=secret2`,
			want: `unquoted https://host.com/search?[REDACTED] vs 'https://host.com/q?[REDACTED]' token=[REDACTED]`,
		},
		{
			name: "embedded JSON keys with Unicode escapes are redacted",
			in:   `{"\u0070assword":"topsecret"} and "{\"\\u0061pi_key\":\"k123\"}"`,
			want: `{"\u0070assword":[REDACTED]} and "{\"\\u0061pi_key\":[REDACTED]}"`,
		},
		{
			name: "URL userinfo containing parens and comma-equals is redacted",
			in:   `https://user:p(w)d@host.com/app and https://user:a,b=c@host.com/db`,
			want: `https://[REDACTED]@host.com/app and https://[REDACTED]@host.com/db`,
		},
		{
			name: "Cookie values containing brackets and braces stay redacted",
			in:   `Cookie: a=[foo]; b={bar}`,
			want: `Cookie: [REDACTED]`,
		},
		{
			name: "SECRET_KEY assignment in plain text is redacted without touching object_key",
			in:   `SECRET_KEY=my_opaque_secret object_key=artifacts/run.zip`,
			want: `SECRET_KEY=[REDACTED] object_key=artifacts/run.zip`,
		},
		{
			name: "adjacent single-quoted URLs redact every query",
			in:   `'https://ci.example/a?run=1','https://ci.example/b?code=opaque'`,
			want: `'https://ci.example/a?[REDACTED]','https://ci.example/b?[REDACTED]'`,
		},
		{
			name: "truncated JSON credential container redacts to line end",
			in:   "err: {\"credentials\":{\"pin\":728194\nnext=safe",
			want: "err: {\"credentials\":[REDACTED]\nnext=safe",
		},
		{
			name: "truncated JSON credential container with unclosed quote redacts to EOF",
			in:   `{"credentials":{"pin":"728194`,
			want: `{"credentials":[REDACTED]`,
		},
		{
			name: "unclosed bracket on sensitive container key inside JSON string preserves sibling",
			in:   `{"msg":"credentials=[abc","arr":"]"}`,
			want: `{"msg":"credentials=[REDACTED]","arr":"]"}`,
		},
		{
			name: "four-backtick key and value",
			in:   "````password```` = ````sunflower-42````",
			want: "````password```` = [REDACTED]",
		},
		{
			name: "escaped backtick does not open a code span",
			in:   "Escaped \\` marker; password=abc`def123 user=bob",
			want: "Escaped \\` marker; password=[REDACTED] user=bob",
		},
		{
			name: "escaped backslash before a code span keeps the closing backtick",
			in:   "Escaped \\\\`code password=abc` tail",
			want: "Escaped \\\\`code password=[REDACTED]` tail",
		},
		{
			name: "escaped backtick then a code span keeps the closing backtick",
			in:   "\\``password=abc` tail",
			want: "\\``password=[REDACTED]` tail",
		},
		{
			name: "plain URL query value",
			in:   `https://ci.example/callback?token=opaque-secret next`,
			want: `https://ci.example/callback?[REDACTED] next`,
		},
		{
			name: "bracketed URL query parameter name",
			in:   `https://ci.example/callback?token[]=opaque-secret next`,
			want: `https://ci.example/callback?[REDACTED] next`,
		},
		{
			name: "brackets around a URL with a bracketed query parameter",
			in:   `[see https://ci.example/callback?a[b][c]=opaque-secret] next`,
			want: `[see https://ci.example/callback?[REDACTED]] next`,
		},
		{
			name: "bracketed Postgres URL query value",
			in:   `postgres://db.example/app?password=[abc]tail-secret, next`,
			want: `postgres://db.example/app?[REDACTED], next`,
		},
		{
			name: "text attached to a bracketed credential",
			in:   `{"message":"password=[abc]tail-secret","ok":1}`,
			want: `{"message":"password=[REDACTED]","ok":1}`,
		},
		{
			name: "bracketed credential at the end of an escaped JSON string",
			in:   `{\"message\":\"password=[abc]\",\"ok\":1}`,
			want: `{\"message\":\"password=[REDACTED]\",\"ok\":1}`,
		},
		{
			name: "embedded JSON array followed by an escaped newline",
			in:   `{\"secrets\":[1]\n}, next`,
			want: `{\"secrets\":[REDACTED]\n}, next`,
		},
		{
			name: "bracketed cookie value followed by more cookies",
			in:   `cookies=[a]b; c=d next`,
			want: `cookies=[REDACTED] next`,
		},
		{
			name: "bracketed cookie value directly followed by another cookie",
			in:   `cookies=[a]; c=d next`,
			want: `cookies=[REDACTED] next`,
		},
		{
			name: "JSON cookie array keeps the enclosing brace",
			in:   `{"cookies":[1]}`,
			want: `{"cookies":[REDACTED]}`,
		},
		{
			name: "JSON null cookies keep the enclosing brace",
			in:   `{"cookies":null}`,
			want: `{"cookies":null}`,
		},
		{
			name: "backslash text attached to a bracketed credential",
			in:   `password=[abc]\tail-secret next`,
			want: `password=[REDACTED] next`,
		},
		{
			name: "deeply nested brackets in a URL query",
			in:   `https://ci.example/cb?a[b[c[d]]]=opaque-secret next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "unmatched bracket inside a URL query",
			in:   `https://ci.example/cb?token=abc]tail-secret next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "unmatched bracket inside a Postgres URL query",
			in:   `postgres://db.example/app?password=abc]tail-secret, next`,
			want: `postgres://db.example/app?[REDACTED], next`,
		},
		{
			name: "brackets around a URL followed by punctuation",
			in:   `[https://ci.example/cb?a=b], next`,
			want: `[https://ci.example/cb?[REDACTED]], next`,
		},
		{
			name: "markdown link with a URL label",
			in:   `[https://ci.example/cb?a=b](https://ci.example/x)`,
			want: `[https://ci.example/cb?[REDACTED]](https://ci.example/x)`,
		},
		{
			name: "bracketed URL inside a code span",
			in:   "`[https://ci.example/cb?a=b]` next",
			want: "`[https://ci.example/cb?[REDACTED]]` next",
		},
		{
			name: "bracketed URL at the end of an escaped JSON string",
			in:   `{\"m\":\"[https://ci.example/cb?a=b]\"}`,
			want: `{\"m\":\"[https://ci.example/cb?[REDACTED]]\"}`,
		},
		{
			name: "cookie pairs running into a password key",
			in:   `cookies=abc; password: SECRETM next`,
			want: `cookies=[REDACTED] next`,
		},
		{
			name: "single cookie running into a password key",
			in:   `cookie=abc; password: SECRETM next`,
			want: `cookie=[REDACTED] next`,
		},
		{
			name: "cookie running into an auth scheme",
			in:   `cookies=a;Authorization=Bearer XYZSECRET next`,
			want: `cookies=[REDACTED] next`,
		},
		{
			name: "cookie running into a bracketed password",
			in:   `cookies=a; password=[x SECRETM] next`,
			want: `cookies=[REDACTED] next`,
		},
		{
			name: "apostrophe before a cookie running into a quoted password",
			in:   `can't log in: cookies=abc; password='SECRETM' next`,
			want: `can't log in: cookies=[REDACTED] next`,
		},
		{
			name: "text after a bracketed value running into a quoted key",
			in:   `token=[a]password="SECRETM" next`,
			want: `token=[REDACTED] next`,
		},
		{
			name: "text after a bracketed value running into an unclosed quote",
			in:   `token=[a]password="SECRETM`,
			want: `token=[REDACTED]`,
		},
		{
			name: "plain value running into a quoted key",
			in:   `token=abc.password="SECRETM" next`,
			want: `token=[REDACTED] next`,
		},
		{
			name: "two nested keys",
			in:   `token=[a]password=[b]secret="SECRETM" next`,
			want: `token=[REDACTED] next`,
		},
		{
			name: "escaped JSON string ending in an empty nested key",
			in:   `{\"m\":\"token=[a]password=\",\"k\":1}`,
			want: `{\"m\":\"token=[REDACTED]\",\"k\":1}`,
		},
		{
			name: "JSON string ending in an empty nested key",
			in:   `{"m":"token=[a]password=","k":"v"}`,
			want: `{"m":"token=[REDACTED]","k":"v"}`,
		},
		{
			name: "quoted URL query value",
			in:   `https://ci.example/cb?token="SECRETM" next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "quoted URL query value with a space",
			in:   `https://ci.example/cb?ids[]=1&token="SECRETM x" next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "escaped quoted URL query value",
			in:   `https://ci.example/cb?ids[]=1&token=\"SECRETM\" next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "bracketed URL query value with a space",
			in:   `https://ci.example/cb?ids[]=1&token=[x SECRETM] next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "quoted Postgres URL query value",
			in:   `postgres://db.example/app?ids[]=1&password="SECRETM" next`,
			want: `postgres://db.example/app?[REDACTED] next`,
		},
		{
			name: "JSON URL ending in an empty credential",
			in:   `{"url":"https://ci.example/cb?token=","k":1}`,
			want: `{"url":"https://ci.example/cb?[REDACTED]","k":1}`,
		},
		{
			name: "empty URL credential keeps the following text",
			in:   `https://ci.example/cb?token= next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "escaped JSON URL keeps its closing quote",
			in:   `{\"m\":\"https://ci.example/cb?a=b\",\"k\":1}`,
			want: `{\"m\":\"https://ci.example/cb?[REDACTED]\",\"k\":1}`,
		},
		{
			name: "bracketed URL before an escaped newline keeps the JSON valid",
			in:   `{\"m\":\"[https://ci.example/cb?a=b]\n\",\"k\":1}`,
			want: `{\"m\":\"[https://ci.example/cb?[REDACTED]\",\"k\":1}`,
		},
		{
			name: "markdown bold around a bracketed credential",
			in:   `**password=[a]** next`,
			want: `**password=[REDACTED]** next`,
		},
		{
			name: "parentheses around a bracketed credential",
			in:   `(password=[a]) next`,
			want: `(password=[REDACTED]) next`,
		},
		{
			name: "code span around a bracketed credential",
			in:   "`password=[a]` next",
			want: "`password=[REDACTED]` next",
		},
		{
			name: "cookie holding an auth scheme and another pair",
			in:   `cookies=Bearer SECRETM&b="c" next`,
			want: `cookies=[REDACTED] next`,
		},
		{
			name: "escaped JSON string ending in an unquoted credential",
			in:   `{\"m\":\"password=[abc]tail-secret\",\"k\":1}`,
			want: `{\"m\":\"password=[REDACTED]\",\"k\":1}`,
		},
		{
			name: "URL running into a key with a spaced separator",
			in:   `https://ci.example/cb?ids[]=1&password: SECRETM next`,
			want: `https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "apostrophe before a quoted credential starting with punctuation",
			in:   `can't open https://ci.example/cb?ids[]=1&token='$SECRETM' next`,
			want: `can't open https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "apostrophe before an empty quoted URL parameter",
			in:   `can't open https://ci.example/cb?token=''&code=SECRETM next`,
			want: `can't open https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "apostrophe before a quoted URL parameter starting with a dot",
			in:   `can't open https://ci.example/cb?token='.SECRETM' next`,
			want: `can't open https://ci.example/cb?[REDACTED] next`,
		},
		{
			name: "cookie running into an auth scheme under another key",
			in:   `cookies=a;x=Bearer SECRETM next`,
			want: `cookies=[REDACTED]Bearer [REDACTED] next`,
		},
		{
			name: "Authorization Digest header redacts all parameters and preserves trailing fields",
			in:   `Authorization: Digest username="Mufasa", realm="test", nonce="dcd98b", uri="/dir", response="6629fa", opaque="fqhe" status=401` + "\n" + `next=ok`,
			want: `Authorization: [REDACTED] status=401` + "\n" + `next=ok`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactString(tc.in); got != tc.want {
				t.Errorf("RedactString(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRedactErrorContext_NestedMarshaledJSON(t *testing.T) {
	inner, err := json.Marshal(map[string]string{"password": "secret_val", "user": "bob"})
	if err != nil {
		t.Fatalf("marshal inner: %v", err)
	}
	wrapper, err := json.Marshal(map[string]any{"body": string(inner), "status": 401})
	if err != nil {
		t.Fatalf("marshal wrapper: %v", err)
	}
	outer, err := json.Marshal(map[string]any{"ok": true, "wrapper": string(wrapper)})
	if err != nil {
		t.Fatalf("marshal outer: %v", err)
	}
	payload, err := json.Marshal(map[string]any{"raw_log": string(outer)})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	out, err := RedactErrorContext(payload)
	if err != nil {
		t.Fatalf("RedactErrorContext: %v", err)
	}
	outStr := string(out)
	if strings.Contains(outStr, "secret_val") {
		t.Fatalf("nested marshaled secret leaked: %s", outStr)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal outer: %v", err)
	}
	rawLog, _ := got["raw_log"].(string)
	if !strings.Contains(rawLog, `\\\"password\\\":[REDACTED]`) || !strings.Contains(rawLog, `\\\"user\\\":\\\"bob\\\"`) {
		t.Fatalf("unexpected redacted raw_log: %s", rawLog)
	}

	t.Run("double-marshaled trailing backslash value preserves delimiter", func(t *testing.T) {
		innerBS, err := json.Marshal(map[string]string{"password": `p@ss\`, "user": "bob"})
		if err != nil {
			t.Fatalf("marshal innerBS: %v", err)
		}
		once, err := json.Marshal(string(innerBS))
		if err != nil {
			t.Fatalf("marshal once: %v", err)
		}
		raw, err := json.Marshal(map[string]string{"msg": string(once)})
		if err != nil {
			t.Fatalf("marshal raw: %v", err)
		}
		res, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		var parsed map[string]string
		if err := json.Unmarshal(res, &parsed); err != nil {
			t.Fatalf("unmarshal res: %v", err)
		}
		if strings.Contains(parsed["msg"], "p@ss") {
			t.Fatalf("secret leaked in msg: %s", parsed["msg"])
		}
		if !strings.Contains(parsed["msg"], `\"password\":[REDACTED],\"user\":\"bob\"`) {
			t.Fatalf("delimiter corrupted in msg: %s", parsed["msg"])
		}
	})

	t.Run("marshaled stack log with escaped padded basic header does not leak", func(t *testing.T) {
		innerMsg, err := json.Marshal(map[string]string{"Msg": "header=\"Basic YWI=\"\n", "Other": "\"foo\""})
		if err != nil {
			t.Fatalf("marshal innerMsg: %v", err)
		}
		raw, err := json.Marshal(map[string]string{"stack": string(innerMsg)})
		if err != nil {
			t.Fatalf("marshal raw: %v", err)
		}
		res, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		if strings.Contains(string(res), "YWI=") {
			t.Fatalf("basic header leaked in stack log: %s", string(res))
		}
	})

	t.Run("unbalanced escaped quote after authorization basic padded token does not leak", func(t *testing.T) {
		raw := json.RawMessage(`{"stack":"{\"Msg\":\"authorization=Basic dXNlcjpwYXM=\\\"\\n\",\"Other\":\"\\\"foo\\\"\"}"}`)
		res, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		if strings.Contains(string(res), "dXNlcjpwYXM=") {
			t.Fatalf("authorization basic token leaked: %s", string(res))
		}
	})
}

func TestRedactErrorContext_DynamicMapKeysAndNumericLeaves(t *testing.T) {
	t.Run("redacts PII and secrets in dynamic JSON map keys deterministically", func(t *testing.T) {
		raw := json.RawMessage(`{
			"alice@mattermost.com": "first",
			"bob@mattermost.com": "second",
			"ghp_1234567890abcdef1234567890abcdef": "tok",
			"https://svc:p@ss@db.local/app?token=123": "url val",
			"safe_key": "safe_val"
		}`)
		res, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		outStr := string(res)
		for _, leak := range []string{"alice@mattermost.com", "bob@mattermost.com", "ghp_1234567890abcdef", "p@ss", "token=123"} {
			if strings.Contains(outStr, leak) {
				t.Errorf("key secret leaked %q in %s", leak, outStr)
			}
		}
		var got map[string]any
		if err := json.Unmarshal(res, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got[redactedPlaceholder] != "first" {
			t.Errorf("got[%q] = %v, want %q (map=%v)", redactedPlaceholder, got[redactedPlaceholder], "first", got)
		}
		if got["https://[REDACTED]@db.local/app?[REDACTED]"] != "url val" {
			t.Errorf("unexpected redacted URL key value: %v (map=%v)", got["https://[REDACTED]@db.local/app?[REDACTED]"], got)
		}
		if got["safe_key"] != "safe_val" {
			t.Errorf("safe_key = %v, want safe_val", got["safe_key"])
		}
	})

	t.Run("redacts numeric leaves under direct sensitive keys while preserving metadata numbers", func(t *testing.T) {
		raw := json.RawMessage(`{
			"password": 123456,
			"api_key": 999,
			"auth": {"raw": "secret-val", "expires_in": 3600},
			"token": {"value": "secret-tok", "input_tokens": 1200, "token_count": 42, "has_password": false},
			"secret_version": 3
		}`)
		res, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		var got map[string]any
		if err := json.Unmarshal(res, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got["password"] != redactedPlaceholder {
			t.Errorf("password = %v, want %s", got["password"], redactedPlaceholder)
		}
		if got["api_key"] != redactedPlaceholder {
			t.Errorf("api_key = %v, want %s", got["api_key"], redactedPlaceholder)
		}
		authObj := got["auth"].(map[string]any)
		if authObj["raw"] != redactedPlaceholder || authObj["expires_in"] != float64(3600) {
			t.Errorf("auth = %v", authObj)
		}
		tokObj := got["token"].(map[string]any)
		if tokObj["value"] != redactedPlaceholder || tokObj["input_tokens"] != float64(1200) || tokObj["token_count"] != float64(42) || tokObj["has_password"] != false {
			t.Errorf("token = %v", tokObj)
		}
		if got["secret_version"] != float64(3) {
			t.Errorf("secret_version = %v, want 3", got["secret_version"])
		}
	})

	t.Run("redacts numeric leaves in sensitive containers and arrays while preserving metadata numbers", func(t *testing.T) {
		raw := json.RawMessage(`{
			"credentials": {"pin": 123456, "huge_pin": 1e200000},
			"password": [123456, "abc"],
			"auth": {"raw": "secret-val", "expires_in": 3600, "pin": 9999},
			"token": {"value": "secret-tok", "input_tokens": 100, "output_tokens": 50, "total_tokens": 150, "token_count": 3, "max_age": 60, "secret_num": 888}
		}`)
		res, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		outStr := string(res)
		for _, leak := range []string{"123456", "1e200000", "9999", "888", "secret-val", "secret-tok"} {
			if strings.Contains(outStr, leak) {
				t.Errorf("numeric/container secret leaked %q in %s", leak, outStr)
			}
		}
		var got map[string]any
		if err := json.Unmarshal(res, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		creds := got["credentials"].(map[string]any)
		if creds["pin"] != redactedPlaceholder || creds["huge_pin"] != redactedPlaceholder {
			t.Errorf("credentials = %v", creds)
		}
		pwArr := got["password"].([]any)
		if len(pwArr) != 2 || pwArr[0] != redactedPlaceholder || pwArr[1] != redactedPlaceholder {
			t.Errorf("password = %v", pwArr)
		}
		authObj := got["auth"].(map[string]any)
		if authObj["expires_in"] != float64(3600) || authObj["pin"] != redactedPlaceholder {
			t.Errorf("auth = %v", authObj)
		}
		tokObj := got["token"].(map[string]any)
		if tokObj["input_tokens"] != float64(100) ||
			tokObj["output_tokens"] != float64(50) ||
			tokObj["total_tokens"] != float64(150) ||
			tokObj["token_count"] != float64(3) ||
			tokObj["max_age"] != float64(60) ||
			tokObj["secret_num"] != redactedPlaceholder {
			t.Errorf("token = %v", tokObj)
		}
	})

	t.Run("redacts structured JSON credentials and auth_headers while preserving metadata", func(t *testing.T) {
		raw := json.RawMessage(`{
			"credentials": {"pin": 123456, "user": "bob"},
			"auth_headers": {"X-Custom": "tok-secret"},
			"secrets": {"k": 99},
			"cookies": {"sid": "cookie-secret"},
			"has_password": false,
			"has_token": true,
			"input_tokens": 1200,
			"secret_count": 3,
			"auth_provider": "github"
		}`)
		res, err := RedactErrorContext(raw)
		if err != nil {
			t.Fatalf("RedactErrorContext: %v", err)
		}
		outStr := string(res)
		for _, leak := range []string{"123456", "bob", "tok-secret", "99", "cookie-secret"} {
			if strings.Contains(outStr, leak) {
				t.Errorf("structured container secret leaked %q in %s", leak, outStr)
			}
		}
		var got map[string]any
		if err := json.Unmarshal(res, &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if creds := got["credentials"].(map[string]any); creds["pin"] != redactedPlaceholder || creds["user"] != redactedPlaceholder {
			t.Errorf("credentials = %v", creds)
		}
		if ah := got["auth_headers"].(map[string]any); ah["X-Custom"] != redactedPlaceholder {
			t.Errorf("auth_headers = %v", ah)
		}
		if sec := got["secrets"].(map[string]any); sec["k"] != redactedPlaceholder {
			t.Errorf("secrets = %v", sec)
		}
		if ck := got["cookies"].(map[string]any); ck["sid"] != redactedPlaceholder {
			t.Errorf("cookies = %v", ck)
		}
		if got["has_password"] != false || got["has_token"] != true || got["input_tokens"] != float64(1200) || got["secret_count"] != float64(3) || got["auth_provider"] != "github" {
			t.Errorf("metadata altered: %v", got)
		}
	})

	t.Run("redacts markdown-formatted credential keys while preserving safe markdown", func(t *testing.T) {
		in := "Check `password` = `sunflower-42`, **password**: `secret value`, `token = ghp_1234567890abcdef`, and keep `count` = `42`."
		got := RedactString(in)
		for _, leak := range []string{"sunflower-42", "secret value", "ghp_1234567890abcdef"} {
			if strings.Contains(got, leak) {
				t.Fatalf("markdown credential leaked %q in %q", leak, got)
			}
		}
		if !strings.Contains(got, "`count` = `42`") {
			t.Fatalf("non-sensitive markdown altered: %q", got)
		}
	})

	t.Run("empty credential header does not consume next header and multiline JSON keeps redacting", func(t *testing.T) {
		in := "X-API-Key:\nX-API-Key: supersecret123\n{\n  \"password\":\n    \"json-secret-456\"\n}"
		got := RedactString(in)
		want := "X-API-Key:\nX-API-Key: [REDACTED]\n{\n  \"password\":\n    [REDACTED]\n}"
		if got != want {
			t.Fatalf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("repeated unmatched brackets finish linearly and still redact balanced inner containers", func(t *testing.T) {
		longUnclosed := strings.Repeat("password=[ ", 5800)
		wantLong := strings.Repeat("password=[REDACTED] ", 5800)
		if gotLong := RedactString(longUnclosed); gotLong != wantLong {
			t.Fatalf("long unmatched brackets mismatch (len=%d, want=%d)", len(gotLong), len(wantLong))
		}

		mixed := `password=[ foo password=[1,2] bar=ok`
		wantMixed := `password=[REDACTED] foo password=[REDACTED] bar=ok`
		if gotMixed := RedactString(mixed); gotMixed != wantMixed {
			t.Fatalf("RedactString(%q) = %q, want %q", mixed, gotMixed, wantMixed)
		}
	})

	t.Run("redacts multi-backtick markdown values and interior backticks in unquoted or cookie credentials", func(t *testing.T) {
		inDouble := "token=``ghp_DoubleTickSecret123`` token=``sec`ret456`` token=``unclosed_tick_secret"
		gotDouble := RedactString(inDouble)
		for _, leak := range []string{"ghp_DoubleTickSecret123", "sec`ret456", "ret456", "unclosed_tick_secret"} {
			if strings.Contains(gotDouble, leak) {
				t.Fatalf("multi-backtick secret leaked %q in %q", leak, gotDouble)
			}
		}

		inPlain := "password=abc`def123\nCookie: sid=ck`secret99; Path=/"
		gotPlain := RedactString(inPlain)
		for _, leak := range []string{"abc`def123", "def123", "ck`secret99", "secret99"} {
			if strings.Contains(gotPlain, leak) {
				t.Fatalf("unquoted/cookie interior-backtick secret leaked %q in %q", leak, gotPlain)
			}
		}

		inSpan := "``token = inner`secret77`` and keep ``count=5``"
		gotSpan := RedactString(inSpan)
		if strings.Contains(gotSpan, "inner") || strings.Contains(gotSpan, "secret77") {
			t.Fatalf("multi-backtick markdown span secret leaked in %q", gotSpan)
		}
		if !strings.Contains(gotSpan, "``count=5``") || !strings.HasPrefix(gotSpan, "``token = [REDACTED]``") {
			t.Fatalf("multi-backtick markdown span formatting unexpected: %q", gotSpan)
		}

		for _, tc := range []struct {
			in    string
			leaks []string
		}{
			{"password=abc`def password=ghi`jkl", []string{"abc", "def", "ghi", "jkl"}},
			{"token=`first\npassword=`s3cr3tv4l`", []string{"first", "s3cr3tv4l"}},
			{"token=`first\nmiddleSECRET\npassword=`s3cr3tv4l`", []string{"first", "middleSECRET", "s3cr3tv4l"}},
			{"password=abc`def password=ghi`jklauthorization=Bearer tok123", []string{"abc", "def", "ghi", "jkl", "tok123"}},
			{"password=abc`def password=ghi`Bearer tok123", []string{"abc", "def", "ghi", "tok123"}},
			{"token=`first\npassword=x`apikey opaque123", []string{"first", "opaque123"}},
		} {
			got := RedactString(tc.in)
			for _, leak := range tc.leaks {
				if strings.Contains(got, leak) {
					t.Errorf("interior-backtick secret leaked %q in RedactString(%q) = %q", leak, tc.in, got)
				}
			}
		}

		for _, tc := range []struct{ in, want string }{
			{"password=abc`def password=ghi`basic", "password=[REDACTED] password=[REDACTED]"},
			{"password=abc`def password=ghi`basic,user=bob", "password=[REDACTED] password=[REDACTED],user=bob"},
		} {
			if got := RedactString(tc.in); got != tc.want {
				t.Errorf("RedactString(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})
}

func TestRedactString_NestedCredentialsStayLinear(t *testing.T) {
	elapsed := func(unit string, n int) time.Duration {
		in := strings.Repeat(unit, n) + " keep"
		if strings.HasPrefix(unit, "`") {
			in = "password=`" + strings.Repeat(unit[1:], n) + "` keep"
		}
		best := time.Hour
		for range 3 {
			start := time.Now()
			RedactString(in)
			best = min(best, time.Since(start))
		}
		return best
	}
	// a unit starting with a backtick is wrapped in a backtick-delimited password value, the others stand alone
	units := []string{"token=`", "token=[", "secret={token=", "cookie=", "cookie=a;", "cookie=\"a ", "cookie=a=\"b\";", "cookie=a='b' ", "cookie=[a ", "Cookie: a=b; ", "cookie=`a ", "password=cookie=token=x;a=\"b\";", "password=cookie=a;", "password=`cookie=a "}
	for _, u := range units[:11] {
		units = append(units, "`"+u)
	}
	for _, unit := range units {
		// 8 times the input takes about 8 times as long when linear and 64 times when quadratic.
		if small, large := elapsed(unit, 500), elapsed(unit, 4000); large > 25*small {
			t.Errorf("%q repeated: %s for 500, %s for 4000, want linear growth", unit, small, large)
		}
	}
}
