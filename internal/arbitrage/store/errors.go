package store

import "errors"

// ErrNotFound возвращается когда сегмент не найден в хранилище
var ErrNotFound = errors.New("segment not found")

// ErrInvalidData возвращается при невалидных данных
var ErrInvalidData = errors.New("invalid data")
