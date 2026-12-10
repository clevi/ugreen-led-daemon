// Package rules holds the vocabulary of the LED panel (colors, effects,
// levels and the states of each LED) and, from the latest inputs and
// settings, works out what each LED should look like.
//
// Everything here is pure: no I/O, no clock, no globals that change.
package rules
