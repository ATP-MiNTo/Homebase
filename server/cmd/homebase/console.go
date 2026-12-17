package main

// hideConsole decides from the number of processes attached to this process's console whether to
// detach from it. A count of 1 means this process is alone on a console Windows created for it,
// as for a Run-key start or a double-clicked exe; start.cmd shares its console with cmd.exe and
// node, so its count is higher and its window stays.
func hideConsole(attached uint32) bool { return attached == 1 }
