// Package documents is the driven adapter that reads the text of the
// documents attached to a chat message.
//
// It reads plain text (.txt), Markdown (.md, .markdown) and CSV (.csv) from
// the lower-cased extension of the file name; the type the browser declares
// is ignored. The text must be UTF-8 without NUL: a leading byte order mark
// is dropped and line endings become LF. CSV is kept as text, for the model
// to read. Any other extension is unsupported, and invalid content is
// unreadable. Uploads are read in memory and never written anywhere.
package documents
