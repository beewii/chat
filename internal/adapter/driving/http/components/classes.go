package components

// Class sets shared by the controls of the design system. They are passed
// through the Class prop of shadcn-templ primitives, whose tailwind-merge
// drops the conflicting defaults.
const (
	// focusOutline restores the design system focus indicator, a 2 px ring
	// colored outline, where buttons draw a translucent ring.
	focusOutline = "outline-none focus-visible:ring-0 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"

	// buttonReset removes the primitive button's own type, motion and
	// border so the design system values apply.
	buttonReset = "font-normal text-[14px] leading-[1.45] border-0 bg-clip-border active:not-aria-[haspopup]:translate-y-0 " + focusOutline

	// iconButton is the 40 px square icon button of headers and dialogs.
	iconButton = buttonReset + " size-10 rounded-[8px] bg-transparent p-0 text-muted-foreground hover:bg-accent hover:text-foreground aria-expanded:bg-transparent aria-expanded:text-muted-foreground [&_svg]:size-[18px]"

	// textActionButton is the 32 px text button of headers.
	textActionButton = buttonReset + " h-8 gap-1.5 rounded-[8px] bg-transparent px-2.5 text-[13px] text-muted-foreground hover:bg-accent hover:text-foreground [&_svg]:size-[15px]"

	// menuContent is the floating menu panel.
	menuContent = "rounded-[10px] border border-border bg-card p-1.5 text-[14px] leading-[1.45] text-foreground shadow-md ring-0"

	// menuItem is the 40 px menu row.
	menuItem = "min-h-10 gap-2.5 rounded-[8px] px-2.5 py-0 text-[14px] leading-[1.45] text-foreground cursor-pointer hover:bg-accent focus:bg-accent focus:text-foreground not-data-[variant=destructive]:focus:**:text-foreground [&_svg]:size-[18px] [&_svg:not([class*='size-'])]:size-[18px]"

	// menuSeparator is the 1 px rule between menu groups.
	menuSeparator = "mx-0 my-1 h-px bg-border"
)

// navItemClass styles the 34 px entries of the sidebar; the current one is on
// the selected veil, in weight 500, never marked by color alone.
const navItemClass = "h-auto min-h-[34px] gap-2 rounded-lg px-2.5 py-0 text-[14px] leading-[1.45] font-normal text-foreground hover:bg-sidebar-accent hover:text-foreground active:bg-pressed active:text-foreground data-active:bg-selected data-active:font-medium data-active:text-selected-foreground data-active:hover:bg-selected data-active:hover:text-selected-foreground ring-0 " + focusOutline

// FocusOutline is the focus indicator of the design system, for the links the
// pages style themselves.
const FocusOutline = focusOutline

// messageAction is the 32 px icon button under a message, 44 px below md.
const messageAction = buttonReset + " size-8 rounded-lg bg-transparent p-0 text-muted-foreground hover:bg-hover hover:text-foreground max-md:size-11 [&_svg]:size-4"

// copyIconClass and copiedIconClass swap the icons of a copy button while
// chat.js marks it as done (data-copied), for COPIED_DELAY.
const (
	copyIconClass   = "group-data-copied/copy:hidden"
	copiedIconClass = "hidden text-success group-data-copied/copy:block"
)

// messageActions shows the actions of a message on hover and focus, except
// those of the latest reply and below md, where nothing hovers.
func messageActions(latest bool) string {
	actions := "-ml-1.5 flex-wrap gap-0.5 px-0"
	if latest {
		return actions
	}
	return actions + " md:opacity-0 md:group-hover/turn:opacity-100 md:group-focus-within/turn:opacity-100 transition-opacity duration-(--duration-base)"
}

// roundButton is the 40 px round action of the composer.
const roundButton = buttonReset + " size-10 flex-none rounded-full p-0 [&_svg]:size-[18px]"

// composerPill is the 40 px pill of a composer choice, as tall as its round
// actions: a model or a collection, a trigger or a plain label.
const composerPill = "inline-flex h-10 max-w-[260px] min-w-0 flex-none items-center gap-2 rounded-full border-0 bg-secondary pr-3 pl-3.5 text-[13px] leading-[1.45] font-medium text-foreground"

// composerPillTrigger is a composerPill that opens a choice.
const composerPillTrigger = composerPill + " cursor-pointer shadow-none hover:bg-secondary-hover aria-expanded:bg-secondary-hover disabled:pointer-events-none disabled:opacity-(--opacity-disabled) " + focusOutline

// composerSelect is a composer choice as a native select, before chat.js
// turns it into a pill, or without JavaScript: as tall and as round.
const composerSelect = "min-w-0 max-w-[260px] *:data-[slot=native-select]:h-10 *:data-[slot=native-select]:rounded-full *:data-[slot=native-select]:pr-9 *:data-[slot=native-select]:pl-3.5 *:data-[slot=native-select]:text-[13px] *:data-[slot=native-select-icon]:right-3.5"
