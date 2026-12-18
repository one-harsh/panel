// Package middleware holds every layer a version 1 call passes through, which
// the client and server compose: recovering, scoping, timing out, carrying
// errors across the wire, checking messages against the contract, and holding
// a session to what was declared.
package middleware
