# Safebox storage window – 45 slots, 5 wide × 9 deep.
# The server uses the same slot indices as inventory (0-44 in page 0).
extends Control

signal storage_closed()


func open_storage() -> void:
	open_at(LayoutSpec.ELEMENTS["safebox"].at)


func close_storage() -> void:
	close()
