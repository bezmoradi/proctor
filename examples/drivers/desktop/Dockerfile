FROM proctor-drivers-desktop-base
USER root
RUN apt-get update \
 && apt-get install -y --no-install-recommends gir1.2-gtk-3.0 \
 && rm -rf /var/lib/apt/lists/*
COPY --chmod=0644 notes.py /opt/notes.py
USER desktop
CMD ["python3", "/opt/notes.py"]
