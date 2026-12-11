import gi

gi.require_version("Gdk", "3.0")
gi.require_version("Gtk", "3.0")
from gi.repository import Gdk, GLib, Gtk

GLib.set_prgname("notes")
Gdk.set_program_class("Notes")
window = Gtk.Window(title="Notes")
window.set_default_size(480, 120)
entry = Gtk.Entry()
entry.set_name("note")
window.add(entry)
window.connect("destroy", Gtk.main_quit)
window.show_all()
Gtk.main()
