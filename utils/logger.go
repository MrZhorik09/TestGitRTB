package utils

import "log"

// Просто обёртка над стандартным log.Printf — при желании можно добавить уровни (Info, Error, Debug).
func Info(format string, v ...interface{}) {
	log.Printf("[INFO] "+format, v...)
}

func Error(format string, v ...interface{}) {
	log.Printf("[ERROR] "+format, v...)
}
