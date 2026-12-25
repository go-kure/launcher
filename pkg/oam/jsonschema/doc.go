// Package jsonschema writes launcher's property schemas and type facts as JSON
// Schema 2020-12, for an editor, a form or another program to read.
//
// Types gives the schema of every type registered on an oam.Transformer;
// Object and Property convert declared schemas directly. Share holds the equal
// parts of a finished schema once, under "$defs".
package jsonschema
