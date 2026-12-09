// Package tools holds what every group of persona tools shares: what a tool
// is and which kind it is, the record of what a persona has read, and the box
// a persona calls its tools through. Each group of tools is a package of its
// own beneath this one.
//
// A read tool reads the repository and runs in parallel with other reads; a
// declare tool records what the persona declares and runs in the order asked.
package tools
