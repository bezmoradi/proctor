FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      tini xvfb xdotool xclip \
      pulseaudio pulseaudio-utils \
      dbus at-spi2-core \
      python3 python3-xlib python3-gi gir1.2-atspi-2.0 \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p -m 1777 /tmp/.X11-unix \
 && mkdir -p -m 0755 /etc/proctor-desktop

ARG DESKTOP_UID=1000
ARG DESKTOP_GID=1000
RUN getent group "$DESKTOP_GID" >/dev/null || groupadd --gid "$DESKTOP_GID" desktop \
 && useradd --no-log-init --create-home --uid "$DESKTOP_UID" --gid "$DESKTOP_GID" --shell /bin/sh desktop

COPY --chmod=0755 session.sh /usr/local/bin/proctor-desktop-session
COPY --chmod=0644 pulse.pa /etc/proctor-desktop/pulse.pa

ENV DISPLAY=:99 \
    XDG_RUNTIME_DIR=/tmp/proctor-desktop/runtime \
    DBUS_SESSION_BUS_ADDRESS=unix:path=/tmp/proctor-desktop/bus \
    PULSE_SERVER=unix:/tmp/proctor-desktop/runtime/pulse/native \
    PROCTOR_DESKTOP_SCREEN=1280x800x24

USER desktop
WORKDIR /home/desktop
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/proctor-desktop-session"]
CMD ["sleep", "infinity"]
