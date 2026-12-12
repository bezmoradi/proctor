import gi

gi.require_version("Gdk", "3.0")
gi.require_version("Gtk", "3.0")
from gi.repository import Gdk, GLib, Gtk

LOG_CHARS = 70000

GLib.set_prgname("notes")
Gdk.set_program_class("Notes")
window = Gtk.Window(title="Notes")
window.set_default_size(480, 120)
box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL)
entry = Gtk.Entry()
entry.set_name("note")
box.pack_start(entry, False, False, 0)
log = Gtk.TextView()
log.set_name("log")
log.set_editable(False)
log.set_cursor_visible(False)
log.set_can_focus(False)
log.set_wrap_mode(Gtk.WrapMode.CHAR)
log.get_buffer().set_text("x" * LOG_CHARS + " end")
scroll = Gtk.ScrolledWindow()
scroll.set_min_content_height(60)
scroll.add(log)
box.pack_start(scroll, True, True, 0)
window.add(box)
window.connect("destroy", Gtk.main_quit)
window.show_all()
entry.grab_focus()
Gtk.main()
