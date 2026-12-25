# Flux GPT

Flux GPT is a Windows program that puts several everyday tools into one window: converting files, reading text from scans, and creating images and short videos with AI. It runs on your own computer.

## What you can do with it

| Area | What it does | Needs an AI model? |
|---|---|---|
| **File converter** | Changes images, videos, audio and documents into other formats | No |
| **PDF & OCR** | Makes scanned PDFs and photos searchable, in many languages | No |
| **Images** | Creates and edits images. You describe your idea in a chat | Yes |
| **Videos** | Creates short clips (3 to 5 seconds, no sound) from text or a start picture | Yes |
| **Graphics card** | Shows whether your graphics card is being used | No |
| **Tools** | Installs the helper programs that Flux GPT needs | No |

An audio studio is planned for later.

## What you need

- Windows 10 or 11 (64-bit)
- An internet connection for downloading tools and models
- For images and videos: a graphics card with a current driver that supports Vulkan, plenty of free disk space (models are several GB each) and at least about 16 GB of RAM

## Getting started

1. Unzip the download.
2. Double-click **FluxGPT.exe**.
3. Windows may warn you because the program is not signed. Click **More info**, then **Run anyway**. Only do this if you got the file from a source you trust.
4. Choose German or English. You can switch at any time in the bottom left corner, where you can also choose the light or dark design.

The program opens in its own window (using Microsoft Edge) or in your web browser.

## Converting files

1. Open **File converter**.
2. Drag your files into the box.
3. Pick the format you want.
4. Start the conversion.

Examples of supported formats:

- **Images:** JPG, PNG, WebP, HEIC, AVIF, TIFF, GIF, BMP, ICO
- **Video:** MP4, MKV, MOV, WebM, AVI and more
- **Audio:** MP3, WAV, FLAC, M4A, OGG, Opus and more
- **Documents:** PDF, Word, Excel, PowerPoint, OpenDocument, Markdown, HTML, text, CSV

Which formats you can choose depends on the file you added. If a helper program is missing, Flux GPT tells you and offers to install it.

Tip: converting a PDF to Word often changes the layout. If your PDF is a scan, run text recognition first.

## Reading text from scans

1. Open **PDF & OCR**.
2. Add a PDF, JPG, PNG or TIFF file.
3. Choose the language or languages of the text. There is a search box.
4. Start text recognition.

## Creating images and videos

### First-time setup

Open **Images** or **Videos** and click the **Models** line. You need three things:

1. **A language model.** This is what you chat with.
2. **An image or video model.** This creates the picture or clip.
3. **Two engines.** These are the programs that run the models.

Click **Download** for anything that is missing. If a download is interrupted, click it again and it continues where it stopped. When everything is there, you see **Everything ready**.

You can also add your own model files.

### Creating something

1. Describe your idea in the chat. The assistant may ask a few questions.
2. It writes a prompt (a short description in English) into the **Prompt** box. You can edit it.
3. Choose the size and, for videos, the length.
4. Click **Generate**.

Videos can take several minutes. The length and size you select are what counts, whatever the chat text says.

## Tools

The **Tools** page has install buttons for:

| Tool | Used for | What happens |
|---|---|---|
| FFmpeg | Video and audio | Downloaded automatically |
| ImageMagick | Images | Downloaded automatically |
| Pandoc | Text documents | Downloaded automatically |
| Tesseract | Text recognition | Opens its normal installer |
| OCRmyPDF | Searchable PDFs | Set up automatically, including Python |
| LibreOffice (optional) | Word, Excel, PowerPoint | Opens the download page |

## Where your results are saved

In your **Documents** folder, under **FluxGPT**. There are separate subfolders for converted files, text recognition, images and videos.

## Closing the program

<img width="3440" height="1440" alt="grafik" src="https://github.com/user-attachments/assets/8d29732b-8913-45ae-ad27-7718724b65f6" />


- **Quit** (bottom left) closes Flux GPT completely. Closing the window does the same after a few
