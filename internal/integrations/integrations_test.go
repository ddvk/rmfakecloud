package integrations

import "testing"

func TestProviderMapping(t *testing.T) {
	tests := []struct{ in, name, typ string }{
		{WebdavProvider, "GoogleDrive", "Storage"},
		{LocalfsProvider, "GoogleDrive", "Storage"},
		{FtpProvider, "Dropbox", "Storage"},
		{DropboxProvider, "Dropbox", "Storage"},
		{SlackProvider, "Slack", "Messaging"},
		{IcsProvider, "IcsCalendar", "Calendar"},
	}
	for _, tt := range tests {
		if got := fixProviderName(tt.in); got != tt.name {
			t.Errorf("fixProviderName(%q) = %q, want %q", tt.in, got, tt.name)
		}
		if got := ProviderType(tt.in); got != tt.typ {
			t.Errorf("ProviderType(%q) = %q, want %q", tt.in, got, tt.typ)
		}
	}
}
