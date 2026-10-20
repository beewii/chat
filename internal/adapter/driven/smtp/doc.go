// Package smtp sends informational account-access email through a configured
// SMTP server. It never logs recipients or message bodies.
//
// The message is French and names the deployment's brand as the sender and in
// the text. Headers that may carry non-ASCII text are RFC 2047 encoded, one
// encoded word per line so no header line nears the RFC 5322 limit, and the
// body is quoted-printable, so delivery never depends on 8BITMIME support.
// The message is composed before connecting, and header injection through any
// field is refused first.
package smtp
