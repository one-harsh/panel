// Package charter holds who each persona is: the instructions a model is given
// for that role, written as Markdown files compiled into Panel. Each lens has
// its own file, so tuning one lens changes one file, and every lens is given
// all four, so lenses on a partition share one set of instructions.
package charter
