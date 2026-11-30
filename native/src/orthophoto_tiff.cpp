#include "orthophoto.hpp"
#include <tiffio.h>
#include <algorithm>
#include <cstdint>
#include <cstring>

namespace nt {
void writeOrthophotoTiff(const fs::path& file,int width,int height,double west,double north,
                         double resolution,int epsg,const OrthoRowProducer& produce) {
    // Reserve room for Deflate expansion and tile directories in classic TIFF.
    const char* mode=std::uint64_t(width)*height >= (1ULL<<29) ? "w8" : "w";
#ifdef _WIN32
    auto handle=TIFFOpenW(file.c_str(),mode);
#else
    auto handle=TIFFOpen(file.c_str(),mode);
#endif
    std::unique_ptr<TIFF,decltype(&TIFFClose)> tif(handle,TIFFClose);
    if (!tif) throw std::runtime_error("Cannot create orthophoto TIFF");
    auto set=[&](uint32_t tag,auto... values) {
        if (!TIFFSetField(tif.get(),tag,values...)) throw std::runtime_error("Cannot write TIFF tag "+std::to_string(tag));
    };
    constexpr uint32_t tileSize=256;
    const bool tiled=width>=static_cast<int>(tileSize) && height>=static_cast<int>(tileSize);
    set(TIFFTAG_IMAGEWIDTH,width);
    set(TIFFTAG_IMAGELENGTH,height);
    if (tiled) {
        set(TIFFTAG_TILEWIDTH,tileSize);
        set(TIFFTAG_TILELENGTH,tileSize);
    }
    set(TIFFTAG_SAMPLESPERPIXEL,4);
    set(TIFFTAG_BITSPERSAMPLE,8);
    set(TIFFTAG_PHOTOMETRIC,PHOTOMETRIC_RGB);
    set(TIFFTAG_PLANARCONFIG,PLANARCONFIG_CONTIG);
    set(TIFFTAG_ORIENTATION,ORIENTATION_TOPLEFT);
    uint16_t alpha=EXTRASAMPLE_UNASSALPHA;
    set(TIFFTAG_EXTRASAMPLES,1,&alpha);
    set(TIFFTAG_COMPRESSION,COMPRESSION_ADOBE_DEFLATE);
    set(TIFFTAG_PREDICTOR,PREDICTOR_HORIZONTAL);
    if (!tiled) {
        const auto rowsPerStrip=std::max<uint32_t>(1,std::min<uint32_t>(static_cast<uint32_t>(height),64));
        set(TIFFTAG_ROWSPERSTRIP,rowsPerStrip);
    }

    // OGC GeoTIFF 1.1 tags. The tiepoint is the outer corner of pixel (0,0).
    constexpr uint32_t scaleTag=33550,tieTag=33922,keysTag=34735;
    const TIFFFieldInfo fields[]={
        {scaleTag,-1,-1,TIFF_DOUBLE,FIELD_CUSTOM,1,1,const_cast<char*>("ModelPixelScaleTag")},
        {tieTag,-1,-1,TIFF_DOUBLE,FIELD_CUSTOM,1,1,const_cast<char*>("ModelTiepointTag")},
        {keysTag,-1,-1,TIFF_SHORT,FIELD_CUSTOM,1,1,const_cast<char*>("GeoKeyDirectoryTag")},
        {34737,-1,-1,TIFF_ASCII,FIELD_CUSTOM,1,0,const_cast<char*>("GeoAsciiParamsTag")}
    };
    if (TIFFMergeFieldInfo(tif.get(),fields,4)<0) throw std::runtime_error("Cannot register GeoTIFF tags");
    const double scale[]={resolution,resolution,0},tie[]={0,0,0,west,north,0};
    set(scaleTag,3,scale);
    set(tieTag,6,tie);
    if (epsg) {
        const uint16_t keys[]={1,1,1,3, 1024,0,1,1, 1025,0,1,1, 3072,0,1,static_cast<uint16_t>(epsg)};
        set(keysTag,16,keys);
    } else {
        constexpr char citation[]="Model-local grid|";
        const uint16_t keys[]={1,1,1,4, 1024,0,1,32767, 1025,0,1,1,
                               1026,34737,sizeof(citation)-1,0, 3076,0,1,9001};
        set(34737,citation);
        set(keysTag,20,keys);
    }

    if (!tiled) {
        uint32_t row=0;
        produce([&](unsigned char* bytes) {
            if (TIFFWriteScanline(tif.get(),bytes,row++,0)<0) throw std::runtime_error("Cannot write orthophoto scanline");
        });
        if (row!=static_cast<uint32_t>(height) || !TIFFWriteDirectory(tif.get())) throw std::runtime_error("Cannot finish orthophoto TIFF");
        return;
    }

    const auto rowBytes=std::size_t(width)*4;
    const auto tileRowBytes=std::size_t(tileSize)*4;
    const auto tileBytes=tileRowBytes*tileSize;
    const uint32_t tilesAcross=(static_cast<uint32_t>(width)+tileSize-1)/tileSize;
    const uint32_t bufferRows=std::min<uint32_t>(tileSize,static_cast<uint32_t>(height));
    Bytes bandBuffer(rowBytes*bufferRows,0);
    Bytes tileBuffer(tileBytes,0);
    Bytes emptyEncoded;
    bool reuseEmpty=true;

    auto flushTileBand=[&](uint32_t tileRow,uint32_t filledRows) {
        const uint32_t y0=tileRow*tileSize;
        for (uint32_t tx=0;tx<tilesAcross;++tx) {
            const uint32_t x0=tx*tileSize;
            const uint32_t copyW=std::min<uint32_t>(tileSize,static_cast<uint32_t>(width)-x0);
            const std::size_t copyBytes=std::size_t(copyW)*4;
            bool anyNonZero=false;
            for (uint32_t ty=0;ty<filledRows && !anyNonZero;++ty) {
                const unsigned char* src=bandBuffer.data()+std::size_t(ty)*rowBytes+std::size_t(x0)*4;
                for (std::size_t k=0;k<copyBytes;++k) if (src[k]) { anyNonZero=true; break; }
            }
            const ttile_t tileIndex=TIFFComputeTile(tif.get(),x0,y0,0,0);
            if (!anyNonZero && reuseEmpty && !emptyEncoded.empty()) {
                if (TIFFWriteRawTile(tif.get(),tileIndex,emptyEncoded.data(),emptyEncoded.size())!=static_cast<tmsize_t>(emptyEncoded.size()))
                    throw std::runtime_error("Cannot write repeated empty orthophoto tile");
                continue;
            }
            if (!anyNonZero) {
                std::fill(tileBuffer.begin(),tileBuffer.end(),0);
                if (TIFFWriteEncodedTile(tif.get(),tileIndex,tileBuffer.data(),tileBytes)<0)
                    throw std::runtime_error("Cannot write empty orthophoto tile");
                if (reuseEmpty) {
                    if (!TIFFFlushData(tif.get())) throw std::runtime_error("Cannot flush orthophoto tile");
                    const auto size=TIFFGetStrileByteCount(tif.get(),tileIndex);
                    if (size && size<=tileBytes+tileBytes/2+256) {
                        emptyEncoded.resize(size);
                        if (TIFFReadRawTile(tif.get(),tileIndex,emptyEncoded.data(),size)!=static_cast<tmsize_t>(size))
                            emptyEncoded.clear();
                    }
                    reuseEmpty=!emptyEncoded.empty();
                }
                continue;
            }
            if (copyW<tileSize || filledRows<tileSize) std::fill(tileBuffer.begin(),tileBuffer.end(),0);
            for (uint32_t ty=0;ty<filledRows;++ty) {
                const unsigned char* src=bandBuffer.data()+std::size_t(ty)*rowBytes+std::size_t(x0)*4;
                std::memcpy(tileBuffer.data()+std::size_t(ty)*tileRowBytes,src,copyBytes);
            }
            if (TIFFWriteEncodedTile(tif.get(),tileIndex,tileBuffer.data(),tileBytes)<0)
                throw std::runtime_error("Cannot write orthophoto tile");
        }
    };

    uint32_t row=0,buffered=0,tileRow=0;
    produce([&](unsigned char* bytes) {
        if (row>=static_cast<uint32_t>(height)) throw std::runtime_error("Too many orthophoto scanlines");
        std::memcpy(bandBuffer.data()+std::size_t(buffered)*rowBytes,bytes,rowBytes);
        ++row;
        ++buffered;
        if (buffered==tileSize || row==static_cast<uint32_t>(height)) {
            flushTileBand(tileRow++,buffered);
            buffered=0;
        }
    });
    if (row!=static_cast<uint32_t>(height) || !TIFFWriteDirectory(tif.get())) throw std::runtime_error("Cannot finish orthophoto TIFF");
}
}
