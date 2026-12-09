// Copyright 2023 The Okteto Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package log

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/fatih/color"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
	lumberjack "gopkg.in/natefinch/lumberjack.v2"
)

var (
	redString = color.New(color.FgHiRed).SprintfFunc()

	greenString = color.New(color.FgGreen).SprintfFunc()

	yellowString = color.New(color.FgHiYellow).SprintfFunc()

	blueString = color.New(color.FgHiBlue).SprintfFunc()

	errorSymbol        = " x "
	coloredErrorSymbol = color.New(color.BgHiRed, color.FgBlack).Sprint(errorSymbol)

	successSymbol        = " ✓ "
	coloredSuccessSymbol = color.New(color.BgGreen, color.FgBlack).Sprint(successSymbol)

	informationSymbol        = " i "
	coloredInformationSymbol = color.New(color.BgHiBlue, color.FgBlack).Sprint(informationSymbol)

	warningSymbol        = " ! "
	coloredWarningSymbol = color.New(color.BgHiYellow, color.FgBlack).Sprint(warningSymbol)

	questionSymbol        = " ? "
	coloredQuestionSymbol = color.New(color.BgHiMagenta, color.FgBlack).Sprint(questionSymbol)

	// InfoLevel is the json level for information
	InfoLevel = "info"
	// WarningLevel is the json level for warning
	WarningLevel = "warn"
	// ErrorLevel is the json level for error
	ErrorLevel = "error"
	// DebugLevel is the json level for debug
	DebugLevel = "debug"
)

type logger struct {
	writer OktetoWriter
	out    *logrus.Logger
	file   *logrus.Entry

	buf     *bytes.Buffer
	spinner *spinnerLogger

	stage      string
	outputMode string

	maskedWords []string
	// masked is the copy of maskedWords that EnableMasking takes
	masked   []string
	isMasked bool

	// mu guards stage, buf and the masking fields: dependencies deployed in parallel log at the same time
	mu sync.RWMutex
}

var log = &logger{
	out: logrus.New(),
}

func init() {
	if runtime.GOOS == "windows" {
		successSymbol = color.New(color.BgGreen, color.FgBlack).Sprint(" + ")
	}
	Init(logrus.WarnLevel)
}

// Init configures the logger for the package to use.
func Init(level logrus.Level) {
	log.out.SetOutput(os.Stdout)
	log.out.SetLevel(level)
	log.writer = log.getWriter(TTYFormat)
	log.mu.Lock()
	log.maskedWords = []string{}
	log.buf = &bytes.Buffer{}
	log.mu.Unlock()
	spinner := newSpinner()
	log.spinner = &spinnerLogger{
		sp:             spinner,
		isActive:       spinner.Active,
		spinnerSupport: !loadBool(OktetoDisableSpinnerEnvVar) && IsInteractive(),
	}
}

// ConfigureFileLogger configures the file to write
func ConfigureFileLogger(dir, version string) {
	fileLogger := logrus.New()
	fileLogger.SetFormatter(&logrus.TextFormatter{
		DisableColors: true,
		FullTimestamp: true,
	})

	logPath := filepath.Join(dir, "okteto.log")
	rolling := getRollingLog(logPath)
	fileLogger.SetOutput(rolling)
	fileLogger.SetLevel(logrus.DebugLevel)

	actionID := uuid.New().String()
	log.file = fileLogger.WithFields(logrus.Fields{"action": actionID, "version": version})
}

func getRollingLog(path string) io.Writer {
	return &lumberjack.Logger{
		Filename:   path,
		MaxSize:    1, // megabytes
		MaxBackups: 10,
		MaxAge:     28, // days
		Compress:   true,
	}
}

// SetLevel sets the level of the main logger
func SetLevel(level string) {
	l, err := logrus.ParseLevel(level)
	if err == nil {
		log.out.SetLevel(l)
	}
}

// GetLevel gets the level of the main logger
func GetLevel() string {
	l := log.out.Level
	return l.String()
}

// GetOutputFormat returns the output format of the command
func GetOutputFormat() string {
	return log.outputMode
}

// GetOutput returns the log output
func GetOutput() io.Writer {
	return log.out.Out
}

// SetOutput sets the log output
func SetOutput(output io.Writer) {
	log.out.SetOutput(output)
}

// SetOutputFormat sets the output format
func SetOutputFormat(format string) {
	log.writer = log.getWriter(format)
	log.spinner.spinnerSupport = !loadBool(OktetoDisableSpinnerEnvVar) && IsInteractive()
}

// GetOutputWriter returns the output writer
func GetOutputWriter() OktetoWriter {
	return log.writer
}

// SetStage sets the stage of the logger
func SetStage(stage string) {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.stage = stage
}

// GetStage returns the stage of the logger
func GetStage() string {
	return log.getStage()
}

func (l *logger) getStage() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.stage
}

// getStageOrSet returns the stage of the logger, setting it to stage when it is empty
func (l *logger) getStageOrSet(stage string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stage == "" {
		l.stage = stage
	}
	return l.stage
}

// writeRawToBuffer adds msg to the buffer of the running command, without a new line
func (l *logger) writeRawToBuffer(msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf.WriteString(msg)
}

// writeToBuffer adds a line to the buffer of the running command
func (l *logger) writeToBuffer(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf.WriteString(line)
	l.buf.WriteString("\n")
}

// IsDebug checks if the level of the main logger is DEBUG or TRACE
func IsDebug() bool {
	return log.out.GetLevel() >= logrus.DebugLevel
}

// Debug writes a debug-level log
func Debug(args ...interface{}) {
	log.writer.Debug(args...)
}

// Debugf writes a debug-level log with a format
func Debugf(format string, args ...interface{}) {
	log.writer.Debugf(format, args...)
}

// Info writes an info-level log
func Info(args ...interface{}) {
	log.writer.Info(args...)
}

// Infof writes an info-level log with a format
func Infof(format string, args ...interface{}) {
	log.writer.Infof(format, args...)
}

// Error writes an error-level log
func Error(args ...interface{}) {
	log.writer.Error(args...)
}

// Errorf writes an error-level log with a format
func Errorf(format string, args ...interface{}) {
	log.writer.Errorf(format, args...)
}

// Fatalf writes an error-level log with a format
func Fatalf(format string, args ...interface{}) {
	log.writer.Fatalf(format, args...)
}

// Yellow writes a line in yellow
func Yellow(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Yellow("%s", msg)
}

// Green writes a line in green
func Green(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Green("%s", msg)
}

// BlueString returns a string in blue
func BlueString(format string, args ...interface{}) string {
	return blueString(format, args...)
}

// RedString returns a string in red
func RedString(format string, args ...interface{}) string {
	return redString(format, args...)
}

// BlueBackgroundString returns a string in a blue background
func BlueBackgroundString(format string, args ...interface{}) string {
	return blueString(format, args...)
}

// Success prints a message with the success symbol first, and the text in green
func Success(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Success("%s", msg)
}

// Information prints a message with the information symbol first, and the text in blue
func Information(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Information("%s", msg)
}

// Question prints a message with the question symbol first, and the text in magenta
func Question(format string, args ...interface{}) error {
	return log.writer.Question(format, args...)
}

// Warning prints a message with the warning symbol first, and the text in yellow
func Warning(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Warning("%s", msg)
}

// FWarning prints a message with the warning symbol first, and the text in yellow to a specific writer
func FWarning(w io.Writer, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.FWarning(w, "%s", msg)
}

// Hint prints a message with the text in blue
func Hint(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Hint("%s", msg)
}

// Fail prints a message with the error symbol first, and the text in red
func Fail(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Fail("%s", msg)
}

// Println writes a line with colors
func Println(args ...interface{}) {
	msg := fmt.Sprint(args...)
	msg = redactMessage(msg)
	log.writer.Println(msg)
}

// FPrintln writes a line with colors to specific writer
func FPrintln(w io.Writer, args ...interface{}) {
	msg := fmt.Sprint(args...)
	msg = redactMessage(msg)
	log.writer.FPrintln(w, msg)
}

// Print writes a line with colors
func Print(args ...interface{}) {
	msg := fmt.Sprint(args...)
	msg = redactMessage(msg)
	log.writer.Print(msg)
}

// Printf writes a line with format
func Printf(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.Print(msg)
}

// IsInteractive checks if the writer is interactive
func IsInteractive() bool {
	return log.writer.IsInteractive()
}

// AddMaskedWord adds a new word to be redacted, only if longer than 5 chars
func AddMaskedWord(word string) {
	addMaskedWord(word, false)
}

// AddMaskedSecret adds a secret value to be redacted whatever its length.
// The lines of a multiline value are still redacted only if longer than 5
// chars, so a line like "}" doesn't redact every brace of the output
func AddMaskedSecret(value string) {
	addMaskedWord(value, true)
}

func addMaskedWord(word string, always bool) {
	clean := strings.TrimSpace(word)

	// only mask words longer than 5 chars (i.e. 'true' and 'false' won't be masked)
	minCharsToMask := 5
	if clean == "" || (!always && len(clean) <= minCharsToMask) {
		return
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	log.maskedWords = append(log.maskedWords, clean)

	crossPlatformCleanWord := strings.ReplaceAll(clean, "\r\n", "\n")
	lines := strings.Split(crossPlatformCleanWord, "\n")
	for _, line := range lines {
		cleanLine := strings.TrimSpace(line)
		if len(cleanLine) <= minCharsToMask {
			continue
		}
		log.maskedWords = append(log.maskedWords, cleanLine)
	}
}

// EnableMasking starts redacting all variables
func EnableMasking() {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.isMasked = true
	log.masked = append([]string(nil), log.maskedWords...)
}

// DisableMasking will stop redacting secrets and vars
func DisableMasking() {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.isMasked = false
}

func redactMessage(message string) string {
	log.mu.RLock()
	defer log.mu.RUnlock()
	if log.isMasked {
		return mask(message, log.masked)
	}
	return message
}

// mask replaces the masked values and the GitHub tokens in message with "***". It finds
// both in the original message and masks the union of what they cover: a value that holds
// a token is masked whole, and a value that is part of a token, such as "github" in
// "github_pat_…", doesn't break the token's shape and leave the rest of it in the clear.
func mask(message string, values []string) string {
	spans := githubTokenPattern.FindAllStringIndex(message, -1)
	for _, value := range values {
		if value == "" {
			continue
		}
		for start := 0; ; {
			i := strings.Index(message[start:], value)
			if i < 0 {
				break
			}
			spans = append(spans, []int{start + i, start + i + len(value)})
			start += i + len(value)
		}
	}
	if len(spans) == 0 {
		return message
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })

	var sb strings.Builder
	written := 0
	start, end := spans[0][0], spans[0][1]
	for _, span := range spans[1:] {
		if span[0] < end {
			end = max(end, span[1])
			continue
		}
		sb.WriteString(message[written:start])
		sb.WriteString("***")
		written = end
		start, end = span[0], span[1]
	}
	sb.WriteString(message[written:start])
	sb.WriteString("***")
	sb.WriteString(message[end:])
	return sb.String()
}

// GetOutputBuffer returns a copy of the buffer of the running command.
// It is a copy so that it can be read while dependencies deployed in parallel keep logging
func GetOutputBuffer() *bytes.Buffer {
	log.mu.RLock()
	defer log.mu.RUnlock()
	return bytes.NewBuffer(append([]byte(nil), log.buf.Bytes()...))
}

// AddToBuffer logs into the buffer but does not print anything
func AddToBuffer(level, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	msg = redactMessage(msg)
	log.writer.AddToBuffer(level, "%s", msg)
}

func loadBool(env string) bool {
	value := os.Getenv(env)
	if value == "" {
		value = "false"
	}
	boolValue, err := strconv.ParseBool(value)
	if err != nil {
		Yellow("'%s' is not a valid value for environment variable %s", value, env)
	}
	return boolValue
}
