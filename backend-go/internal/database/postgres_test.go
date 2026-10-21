package database

import (
	"strings"
	"testing"
)

func TestMaskConnString(t *testing.T) {
	tests := []struct {
		name string
		// connStr is the connection string handed to maskConnString.
		connStr string
		// secrets must not survive masking in any form.
		secrets []string
		// wantExact asserts the whole masked output when wantExactSet is true.
		wantExact    string
		wantExactSet bool
	}{
		{
			name:    "short url",
			connStr: "postgres://appuser:S3cr3t@db.host:5432/db",
			secrets: []string{"S3cr3t"},
		},
		{
			name:    "url with query",
			connStr: "postgres://appuser:S3cr3t@db.host:5432/mydb?sslmode=require",
			secrets: []string{"S3cr3t"},
		},
		{
			name:    "long url",
			connStr: "postgresql://appuser:S3cr3t@very-long-host-name.example.internal:5432/production_database?sslmode=verify-full",
			secrets: []string{"S3cr3t"},
		},
		{
			name:    "password query parameter",
			connStr: "postgres://appuser@db.host:5432/mydb?password=S3cr3t&sslmode=require",
			secrets: []string{"S3cr3t"},
		},
		{
			name:    "percent encoded password",
			connStr: "postgres://appuser:p%40ss%3Aw0rd@db.host:5432/mydb",
			secrets: []string{"p%40ss%3Aw0rd", "p@ss:w0rd"},
		},
		{
			name:    "unencoded at sign in password",
			connStr: "postgres://appuser:p@ss@db.host:5432/mydb",
			secrets: []string{"p@ss"},
		},
		{
			name:    "key value unquoted",
			connStr: "host=db.host port=5432 dbname=mydb user=appuser sslmode=require password=S3cr3t",
			secrets: []string{"S3cr3t"},
		},
		{
			name:    "key value single quoted",
			connStr: "host=db.host user=appuser password='S3 cr3t'",
			secrets: []string{"S3 cr3t"},
		},
		{
			name:    "key value double quoted",
			connStr: `host=db.host user=appuser password="S3cr3t"`,
			secrets: []string{"S3cr3t"},
		},
		{
			// lib/pq accepts a backslash-escaped space in an unquoted value, so the
			// password here is "S3 cr3t". Masking must consume the whole value.
			name:    "key value backslash escaped space",
			connStr: `host=db.host user=appuser password=S3\ cr3t`,
			secrets: []string{"S3", "cr3t"},
		},
		{
			name:    "key value backslash escaped quote",
			connStr: `host=db.host user=appuser password=S3\'cr3t`,
			secrets: []string{"S3", "cr3t"},
		},
		{
			// The password is not the last field, so masking must stop at the space
			// and leave the following fields intact.
			name:         "key value password not last",
			connStr:      `host=db.host password=S3cr3t user=appuser sslmode=require`,
			secrets:      []string{"S3cr3t"},
			wantExact:    `host=db.host password=*** user=appuser sslmode=require`,
			wantExactSet: true,
		},
		{
			// Escaped space inside the password, with another field after it: the
			// mask has to consume the escape and still stop at the real separator.
			name:         "key value escaped space then another field",
			connStr:      `host=db.host password=S3\ cr3t user=appuser`,
			secrets:      []string{"S3", "cr3t"},
			wantExact:    `host=db.host password=*** user=appuser`,
			wantExactSet: true,
		},
		{
			// A non-password value that itself contains "password=" must not be
			// mistaken for the password field, and the real field after it still
			// has to be masked.
			name:         "password literal inside another value",
			connStr:      `application_name='password=' password='S3cr3t'`,
			secrets:      []string{"S3cr3t"},
			wantExact:    `application_name='password=' password=***`,
			wantExactSet: true,
		},
		{
			// The anchor must still match a password that is the very first
			// field, where there is no separator in front of it.
			name:         "key_value_password_first",
			connStr:      `password=S3cr3t host=db.host user=appuser`,
			secrets:      []string{"S3cr3t"},
			wantExact:    `password=*** host=db.host user=appuser`,
			wantExactSet: true,
		},
		{
			// A newline is a valid field separator for lib/pq, so the anchor has
			// to accept any whitespace and not just a space.
			name:         "key_value_password_after_newline",
			connStr:      "host=db.host\npassword=S3cr3t\nuser=appuser",
			secrets:      []string{"S3cr3t"},
			wantExact:    "host=db.host\npassword=***\nuser=appuser",
			wantExactSet: true,
		},
		{
			// lib/pq splits fields on unicode.IsSpace, which is wider than the
			// regex \s class; these separators must not hide the password.
			name:         "key_value_vertical_tab_separator",
			connStr:      "host=127.0.0.1\vpassword=S3cr3t user=u",
			secrets:      []string{"S3cr3t"},
			wantExact:    "host=127.0.0.1\vpassword=*** user=u",
			wantExactSet: true,
		},
		{
			name:         "key_value_nbsp_separator",
			connStr:      "host=127.0.0.1\u00a0password=S3cr3t user=u",
			secrets:      []string{"S3cr3t"},
			wantExact:    "host=127.0.0.1\u00a0password=*** user=u",
			wantExactSet: true,
		},
		{
			name:         "key_value_next_line_separator",
			connStr:      "host=127.0.0.1\u0085password=S3cr3t user=u",
			secrets:      []string{"S3cr3t"},
			wantExact:    "host=127.0.0.1\u0085password=*** user=u",
			wantExactSet: true,
		},
		{
			name:         "key_value_em_space_separator",
			connStr:      "host=127.0.0.1\u2003password=S3cr3t user=u",
			secrets:      []string{"S3cr3t"},
			wantExact:    "host=127.0.0.1\u2003password=*** user=u",
			wantExactSet: true,
		},
		{
			// lib/pq reads the next key straight after a closing quote, with no
			// separator in between.
			name:         "key_value_password_after_quoted_value",
			connStr:      `host=127.0.0.1 user='u'password='S3cr3t'`,
			secrets:      []string{"S3cr3t"},
			wantExact:    `host=127.0.0.1 user='u'password=***`,
			wantExactSet: true,
		},
		{
			name:         "key_value_password_after_quoted_application_name",
			connStr:      `application_name='x'password=S3cr3t`,
			secrets:      []string{"S3cr3t"},
			wantExact:    `application_name='x'password=***`,
			wantExactSet: true,
		},
		{
			name:         "unparseable url",
			connStr:      "postgres://appuser:S3cr3t@db.host/%zz",
			secrets:      []string{"S3cr3t"},
			wantExact:    unparseableConnString,
			wantExactSet: true,
		},
		{
			name:         "url without password is unchanged",
			connStr:      "postgres://appuser@db.host:5432/mydb?sslmode=require",
			wantExact:    "postgres://appuser@db.host:5432/mydb?sslmode=require",
			wantExactSet: true,
		},
		{
			name:         "empty string",
			connStr:      "",
			wantExact:    "",
			wantExactSet: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := maskConnString(tt.connStr)

			for _, secret := range tt.secrets {
				if strings.Contains(got, secret) {
					t.Fatalf("masked connection string still contains %q: %s", secret, got)
				}
			}

			if tt.wantExactSet && got != tt.wantExact {
				t.Fatalf("expected %q, got %q", tt.wantExact, got)
			}
			if !tt.wantExactSet && got == "" {
				t.Fatalf("masked connection string must not be empty for %q", tt.connStr)
			}
		})
	}
}
