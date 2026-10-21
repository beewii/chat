// Package documents is the driven adapter that reads the text of the
// documents attached to a chat message.
//
// Extractor tells formats apart by their signature first: %PDF- for PDF, a
// ZIP archive holding word/document.xml for DOCX or the OpenDocument text
// mimetype for ODT. Other files are told apart by the lower-cased extension of
// their name; the type the browser declares is ignored. Plain text (.txt),
// Markdown (.md, .markdown) and CSV (.csv) must be UTF-8 without NUL: a
// leading byte order mark is dropped and line endings become LF, and CSV is
// kept as text, for the model to read. Any other file is unsupported; a file
// that is not UTF-8 text, or that claims .docx, .odt or .pdf without its
// signature, is unreadable.
//
// DOCX, ODT and PDF are read with the go-anon walkers (pdfcpu and godocx, pure
// Go), one paragraph or PDF line per line of text; DOCX tables are not read.
// The walkers read a file, so the upload is written to a temporary file with
// mode 0600 in the system temporary directory and removed before returning:
// the server needs a writable temporary directory, and no file outlives the
// read. An archive with more than 10,000 entries or 64 MiB once expanded is
// refused before it is read. pdfcpu's configuration directory is disabled,
// and a parser panic or error, including a PDF protected by a user password,
// makes the document unreadable. A PDF whose pages are all images is refused
// as scanned: optical character recognition is not available. In a PDF with
// text, each image page is marked "[Page N : image non lue]" after the text.
// Control characters of the walker output are dropped; a PDF font without a
// Unicode map yields raw glyph codes, NUL included, so a text where they reach
// one character in twenty is unreadable.
package documents
