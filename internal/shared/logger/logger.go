/*
 *    Copyright 2026 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 */

// Package logger writes vfox diagnostics to stderr. stdout is left for the
// command's own result: a JSON document, shell code or a path. A formatted
// message ends with a newline.
package logger

import (
	"fmt"
	"os"
	"strings"
)

type LoggerLevel int

// the smaller the level, the more logs.
const (
	DebugLevel LoggerLevel = iota
	InfoLevel
	WarnLevel
	ErrorLevel
)

var currentLevel = InfoLevel

func SetLevel(_level LoggerLevel) {
	currentLevel = _level
}

func Log(level LoggerLevel, args ...interface{}) {
	if currentLevel <= level && os.Stderr != nil {
		fmt.Fprintln(os.Stderr, args...)
	}
}

func Logf(level LoggerLevel, message string, args ...interface{}) {
	if currentLevel <= level && os.Stderr != nil {
		text := fmt.Sprintf(message, args...)
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		fmt.Fprint(os.Stderr, text)
	}
}

func Error(message ...interface{}) {
	Log(ErrorLevel, message...)
}

func Errorf(message string, args ...interface{}) {
	Logf(ErrorLevel, message, args...)
}

func Info(message ...interface{}) {
	Log(InfoLevel, message...)
}

func Infof(message string, args ...interface{}) {
	Logf(InfoLevel, message, args...)
}

func Warn(message ...interface{}) {
	Log(WarnLevel, message...)
}

func Warnf(message string, args ...interface{}) {
	Logf(WarnLevel, message, args...)
}

func Debug(args ...interface{}) {
	Log(DebugLevel, args...)
}

func Debugf(message string, args ...interface{}) {
	Logf(DebugLevel, message, args...)
}
