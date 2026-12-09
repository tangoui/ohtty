package fswatch

import (
	"encoding/binary"
	"reflect"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func TestWindowsDirectoryNotifications(t *testing.T) {
	record := func(action uint32, name string) []byte {
		units := utf16.Encode([]rune(name))
		buf := make([]byte, (12+2*len(units)+3)&^3)
		binary.LittleEndian.PutUint32(buf[4:], action)
		binary.LittleEndian.PutUint32(buf[8:], uint32(2*len(units)))
		for i, u := range units {
			binary.LittleEndian.PutUint16(buf[12+2*i:], u)
		}
		return buf
	}
	first := record(windows.FILE_ACTION_RENAMED_OLD_NAME, "中文 目录\\a.txt")
	binary.LittleEndian.PutUint32(first, uint32(len(first)))
	buf := append(first, record(windows.FILE_ACTION_RENAMED_NEW_NAME, "中文 目录\\b.txt")...)
	var got []string
	handle := func(_ uint32, rel string) { got = append(got, rel) }
	if !readWindowsNotifications(buf, handle) || !reflect.DeepEqual(got, []string{"中文 目录/a.txt", "中文 目录/b.txt"}) {
		t.Fatalf("unexpected records: %q", got)
	}
	if readWindowsNotifications(buf[:len(first)+10], handle) {
		t.Fatal("accepted a truncated notification record")
	}
}
