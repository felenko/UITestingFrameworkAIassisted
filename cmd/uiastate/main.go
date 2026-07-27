// Command uiastate is a throwaway dev tool: reads ElementState (Selected,
// Enabled, Toggle) for a live UIA element to compare against AI-vision
// screenshot judgments. Not for shipping.
//
//	uiastate "<window title>" <name>
package main

import (
	"fmt"
	"os"

	"github.com/felenko/uitest/internal/core/platform"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Println(`usage: uiastate "<window title>" <name>`)
		os.Exit(2)
	}
	title := os.Args[1]
	name := os.Args[2]

	drv := platform.New()
	_ = drv.SetDPIAware()
	w, err := drv.FindWindow(platform.WindowQuery{Title: title, Strategy: "title"})
	if err != nil {
		fmt.Println("FindWindow:", err)
		os.Exit(1)
	}
	st, err := drv.ElementState(w, platform.UIAQuery{Name: name})
	if err != nil {
		fmt.Println("ElementState:", err)
		os.Exit(1)
	}
	fmt.Printf("found=%v name=%q value=%q enabled=%v selected=%v focused=%v toggle=%d bounds=%+v\n",
		st.Found, st.Name, st.Value, st.Enabled, st.Selected, st.Focused, st.Toggle, st.Bounds)
}
